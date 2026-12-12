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
	"github.com/nrynss/ripple"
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
	// Transport carries monitor, model and registry requests. Nil uses net/http.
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
	Mode        string `json:"mode"`
	Amendment   bool   `json:"amendment"`
	Approved    bool   `json:"approved"`
	Unavailable []Gap  `json:"unavailable"`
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

func (a *API) lacks(capability, reason string) {
	a.gaps = append(a.gaps, Gap{capability, reason})
}

// prepareLive selects the real providers. It makes no model call and creates
// no sandbox. A missing setting leaves that capability unavailable.
func (a *API) prepareLive(ctx context.Context, dir string, c Live) error {
	var err error
	a.monitor, err = monitor.New(ctx, monitor.Config{DB: a.db, Directory: dir, Transport: c.Transport, Limits: liveLimits})
	if err != nil {
		return err
	}
	if a.cases, err = ripple.Replay.ReadFile("testdata/cases/cases.json"); err != nil {
		return err
	}
	if a.tests, err = ripple.Replay.ReadFile("internal/evalrun/testdata/tests.json"); err != nil {
		return err
	}
	a.archive = documents.Archive(dir)
	if strings.TrimSpace(c.OpenCodeAPIKey) == "" {
		a.lacks("extraction", "OPENCODE_API_KEY is not configured")
	} else {
		a.extractor = agent.Client{LiveUseVerified: true, APIKey: c.OpenCodeAPIKey, Transport: c.Transport, Archive: documents.Archive(dir)}
	}
	if strings.TrimSpace(c.Sandcovery.APIKey) == "" {
		var pending int
		if err := a.db.Reader().QueryRowContext(ctx, `SELECT count(*) FROM runs WHERE cleanup_status='pending'`).Scan(&pending); err != nil {
			return err
		}
		reason := "SANDCOVERY_API_KEY is not configured"
		if pending != 0 {
			reason += ", and an earlier sandbox could not be confirmed as removed"
		}
		a.lacks("sandbox", reason)
	} else if provider, err := sandcovery.New(c.Sandcovery); err != nil {
		a.lacks("sandbox", "Sandcovery settings are invalid")
	} else {
		a.sandbox = provider
	}
	// With no approved provider the resolver queues manual translation.
	a.translator = outreach.Translator{Resolver: discovery.Resolver{Transport: c.Transport}}
	a.lacks("translation", "no translation provider is approved")
	return nil
}

// How long startup waits for earlier sandboxes before serving without one.
const recoveryWait = 2 * time.Second

// recoverSandbox offers the live provider only once every earlier sandbox with
// a known ID is confirmed removed. A slow provider must not delay startup, so
// recovery continues in the background with the sandbox unavailable.
func (a *API) recoverSandbox(ctx context.Context) {
	if a.sandbox == nil {
		return
	}
	a.setSandboxGap("checking that earlier sandboxes were removed")
	ctx, a.stopRecovery = context.WithCancel(ctx)
	done := make(chan struct{})
	a.records.active.Add(1)
	go func() {
		defer a.records.active.Done()
		defer close(done)
		err := (&impact.Runner{DB: a.db, Provider: a.sandbox}).Recover(ctx)
		if err != nil {
			a.setSandboxGap("an earlier sandbox could not be confirmed as removed")
			return
		}
		// Offer the provider before clearing the reason it was missing.
		a.mu.Lock()
		a.runner.Provider = a.sandbox
		a.mu.Unlock()
		a.setSandboxGap("")
	}()
	select {
	case <-done:
	case <-time.After(recoveryWait):
	}
}

func (a *API) setSandboxGap(reason string) {
	a.gapsMu.Lock()
	defer a.gapsMu.Unlock()
	a.gaps = slices.DeleteFunc(slices.Clone(a.gaps), func(g Gap) bool { return g.Capability == "sandbox" })
	if reason != "" {
		a.lacks("sandbox", reason)
	}
}

func (a *API) workspace(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	var approved bool
	if err := a.db.Reader().QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM approvals WHERE status IN ('active','scheduled'))`).Scan(&approved); err != nil {
		http.Error(w, "workspace unavailable", 503)
		return
	}
	a.gapsMu.Lock()
	gaps := slices.Clone(a.gaps)
	a.gapsMu.Unlock()
	respond(w, 200, workspaceView{Mode: a.mode, Amendment: a.hasAmendment(), Approved: approved, Unavailable: gaps})
}

// amendment pairs a candidate with the checks for its own evidence, so a
// replacement can never be approved against an earlier draft's source.
type amendment struct {
	candidate history.Candidate
	activator *history.Activator
	datedBy   string
}

func (a *API) hasAmendment() bool { return a.amendment.Load() != nil }

func (a *API) current() history.Candidate {
	if c := a.amendment.Load(); c != nil {
		return c.candidate
	}
	return history.Candidate{}
}
