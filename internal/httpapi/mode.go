package httpapi

import (
	"context"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/mcp"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
)

// The operator selects one mode. Nothing falls back from one to the other.
const (
	ModeReplay = "replay"
	ModeLive   = "live"
)

// Live holds provider settings. Open refuses them in replay mode.
type Live struct {
	OpenCodeAPIKey string
	Sandcovery     sandcovery.Config
	// Transport carries monitor, model, registry and tool requests. Nil uses net/http.
	Transport http.RoundTripper
	// PollEvery schedules source checks. Zero leaves only manual ones.
	PollEvery time.Duration
}

// Gap names a capability the workspace cannot offer and the reason. Reasons
// name settings only, never their values or a provider's reply.
type Gap struct {
	Capability string `json:"capability"`
	Reason     string `json:"reason"`
}

type workspaceView struct {
	Mode           string       `json:"mode"`
	Scheme         string       `json:"scheme"`
	Name           string       `json:"name"`
	Jurisdiction   string       `json:"jurisdiction"`
	EvaluationDate string       `json:"evaluation_date"`
	Schemes        []schemeInfo `json:"schemes"`
	Amendment      bool         `json:"amendment"`
	Approved       bool         `json:"approved"`
	Unavailable    []Gap        `json:"unavailable"`
}

const noAmendment = mcp.Unavailable("no reviewed amendment in this workspace")

// bindMode ties a data directory to the mode that created it, so live and
// replay records can never share one. Operations databases created before
// modes existed hold only replay records. Policy history or documents without
// their operations database have no known mode, so neither mode may adopt them.
func bindMode(ctx context.Context, c Config) error {
	db := c.DB.Writer()
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS workspace_mode (singleton INTEGER PRIMARY KEY CHECK(singleton=1),mode TEXT NOT NULL)`); err != nil {
		return err
	}
	var known bool
	if err := db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_mode) OR EXISTS(SELECT 1 FROM workspace_tenant)`).Scan(&known); err != nil {
		return err
	}
	if !known {
		empty, err := c.History.Empty(ctx)
		if err != nil {
			return err
		}
		files, err := os.ReadDir(c.Directory)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if !empty || len(files) != 0 {
			return errors.New("policy history or documents exist without their operations database, so their mode is unknown")
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT OR IGNORE INTO workspace_mode SELECT 1, CASE WHEN EXISTS(SELECT 1 FROM workspace_tenant) THEN 'replay' ELSE ? END`, c.Mode); err != nil {
		return err
	}
	var bound string
	if err := db.QueryRowContext(ctx, "SELECT mode FROM workspace_mode").Scan(&bound); err != nil {
		return err
	}
	if bound != c.Mode {
		return errors.New("data directory belongs to " + bound + " mode")
	}
	return nil
}

// setupSandbox selects the live sandbox provider once for the workspace. It
// makes no provider call and creates no sandbox. A missing or invalid
// setting leaves the sandbox unavailable, reported through the sandbox gap
// merged into every scheme's workspace view.
func (a *API) setupSandbox(ctx context.Context, c Live) error {
	a.verification.check = discovery.Resolver{Transport: c.Transport}.VerifyRelease
	if strings.TrimSpace(c.Sandcovery.APIKey) == "" {
		var pending int
		if err := a.db.Reader().QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE cleanup_status IN ('pending','unknown')`).Scan(&pending); err != nil {
			return err
		}
		reason := "SANDCOVERY_API_KEY is not configured"
		if pending != 0 {
			reason += ", and an earlier sandbox could not be confirmed as removed"
		}
		a.setSandboxGap(reason)
		return nil
	}
	provider, err := impact.NewSandcoveryProvider(c.Sandcovery)
	if err != nil {
		a.setSandboxGap("Sandcovery settings are invalid")
		return nil
	}
	a.sandbox = provider
	return nil
}

// prepareLive builds one scheme's live providers. It makes no model call and
// creates no sandbox. A missing model key leaves extraction unavailable for
// this scheme only.
func (a *API) prepareLive(ctx context.Context, st *schemeState) error {
	c := a.live
	var err error
	st.monitor, err = monitor.New(ctx, monitor.Config{DB: a.db, Directory: a.directory, Transport: c.Transport, Limits: liveLimits, Source: st.scheme.Source()})
	if err != nil {
		return err
	}
	st.archive = documents.Archive(a.directory)
	if strings.TrimSpace(c.OpenCodeAPIKey) == "" {
		st.lacks("extraction", "OPENCODE_API_KEY is not configured")
	} else {
		st.extractor = agent.Client{Instructions: st.scheme.Instructions(), LiveUseVerified: true, APIKey: c.OpenCodeAPIKey, Transport: c.Transport, Archive: documents.Archive(a.directory)}
	}
	st.translator = outreach.Live(st.scheme.Templates, c.Transport)
	return nil
}

// How long startup waits for earlier sandboxes before serving without one.
const recoveryWait = 2 * time.Second

// How often an unaccounted sandbox is checked again.
var recoveryRetry = 30 * time.Second

const unconfirmedSandbox = "an earlier sandbox could not be confirmed as removed"

// recoverSandbox offers the live provider only while every earlier sandbox is
// accounted for. A slow provider must not delay startup, so the checks go on
// in the background until Close, with the sandbox unavailable meanwhile.
func (a *API) recoverSandbox(ctx context.Context) {
	if a.sandbox == nil {
		return
	}
	a.setSandboxGap("checking that earlier sandboxes were removed")
	ctx, a.stopRecovery = context.WithCancel(ctx)
	a.recheck = make(chan struct{}, 1)
	checked := make(chan struct{})
	runner := &impact.Runner{DB: a.db, Provider: a.sandbox}
	a.records.active.Add(1)
	go func() {
		defer a.records.active.Done()
		// Until this first succeeds no run can start, so unfinished records
		// all belong to an earlier process.
		check, first := runner.Recover, true
		for ctx.Err() == nil {
			var retry <-chan time.Time
			if err := check(ctx); err != nil {
				a.withdrawSandbox()
				retry = time.After(recoveryRetry)
			} else {
				check = runner.Reconcile
				// Offer the provider before clearing the reason it was missing.
				a.mu.Lock()
				a.runner.Provider = a.sandbox
				a.mu.Unlock()
				a.setSandboxGap("")
			}
			if first {
				close(checked)
				first = false
			}
			select {
			case <-ctx.Done():
			case <-retry:
			case <-a.recheck:
			}
		}
		if first {
			close(checked)
		}
	}()
	select {
	case <-checked:
	case <-time.After(recoveryWait):
	}
}

func (a *API) withdrawSandbox() {
	a.mu.Lock()
	a.runner.Provider = nil
	a.mu.Unlock()
	a.setSandboxGap(unconfirmedSandbox)
}

// settleSandbox follows a failed run. If its sandbox may still exist, nothing
// new is offered until the background check accounts for it. The run store
// refuses new runs in that state too, so a late call here cannot admit one.
func (a *API) settleSandbox(runner *impact.Runner) {
	if a.recheck == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if open, err := runner.Unresolved(ctx); err == nil && !open {
		return
	}
	a.withdrawSandbox()
	select {
	case a.recheck <- struct{}{}:
	default:
	}
}

func (a *API) setSandboxGap(reason string) {
	a.gapsMu.Lock()
	defer a.gapsMu.Unlock()
	a.sandboxGap = reason
	a.gaps = slices.DeleteFunc(slices.Clone(a.gaps), func(g Gap) bool { return g.Capability == "sandbox" })
	if reason != "" {
		a.gaps = append(a.gaps, Gap{"sandbox", reason})
	}
}

func (a *API) workspace(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	view, err := a.viewFor(r.Context(), st)
	if err != nil {
		http.Error(w, "workspace unavailable", 503)
		return
	}
	respond(w, 200, view)
}

// amendment pairs a candidate with the checks for its own evidence, so a
// replacement can never be approved against an earlier draft's source.
type amendment struct {
	candidate history.Candidate
	activator *history.Activator
	datedBy   string
}
