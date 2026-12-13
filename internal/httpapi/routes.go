// Package httpapi serves one tenant's workspace in either live or replay mode.
package httpapi

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"sync"
	"sync/atomic"

	"github.com/nrynss/keel/job"
	"github.com/nrynss/keel/job/sqlitestore"
	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/keel/stream"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/mcp"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/web"
)

type Reviewer struct{ Tenant, ID string }

type Config struct {
	DB                *sqlite.DB
	History           *history.Store
	Directory, Tenant string
	MCPTokens         map[string]string
	Reviewers         map[string]string
	Evaluator         []byte
	// Mode is ModeReplay or ModeLive and has no default.
	Mode string
	Live Live
	// Scheme comes from a scheme.Registry and has no default. It is the
	// initial active scheme. When Schemes is empty the workspace serves
	// Scheme alone, exactly as a single-scheme workspace always has. When
	// Schemes is non-empty, Scheme must be one of its members.
	Scheme  scheme.Scheme
	Schemes scheme.Registry
}

// schemeState is every scheme-bound piece of workspace state. A built state
// is retained for the life of the process so switching back restores its
// amendment, monitor and drafts without rebuilding. Switching never mutates
// a built state; handlers and jobs capture the state active at their start.
// extractionContext couples an extraction context with its cancel func so
// the pair is published atomically: a switch-back can freshen it while an
// older extraction still runs against the context it captured at start.
type extractionContext struct {
	ctx  context.Context
	stop context.CancelFunc
}

type schemeState struct {
	owner      *API
	scheme     scheme.Scheme
	monitor    *monitor.Monitor
	extractor  agent.Client
	translator outreach.Translator
	amendment  atomic.Pointer[amendment]
	draftMu    sync.RWMutex // publish extraction status and the corresponding amendment together
	archive    documents.Archive
	gaps       []Gap
	// watch and extractionCtx are replaced on every (re)activation. Requests
	// bound to this state read them concurrently with a switch, so they are
	// published atomically and only switched before the state is (re)published
	// as active (see activateState).
	watch         atomic.Pointer[watcher]
	stopPoll      func()
	extractionCtx atomic.Pointer[extractionContext]
	restored      bool // live extraction restore has run for this state
}

type API struct {
	mode      string
	root      context.Context
	directory string
	live      Live
	registry  scheme.Registry
	states    map[string]*schemeState
	statesMu  sync.RWMutex
	activePtr atomic.Pointer[schemeState]
	switchMu  sync.Mutex

	gapsMu       sync.Mutex // guards gaps and sandboxGap; approval can hold mu for a long time
	gaps         []Gap      // sandbox gap mirror, kept for existing in-package tests
	sandboxGap   string     // API-level sandbox reason, "" when offered
	sandbox      sandbox.Provider
	stopRecovery context.CancelFunc
	recheck      chan struct{}
	assistant    http.Handler
	tenant       string
	reviewers    map[string]string
	db           *sqlite.DB
	history      *history.Store
	verification verification
	evaluator    []byte
	runner       *impact.Runner
	records      *records
	jobs         *job.Runner
	mu           sync.Mutex
	closed       bool

	// Mirrors of the active state, refreshed on activation for existing
	// in-package tests. Handlers and jobs never read these; they capture
	// the bound *schemeState instead.
	scheme         scheme.Scheme
	monitor        *monitor.Monitor
	extractor      agent.Client
	translator     outreach.Translator
	archive        documents.Archive
	amendment      *atomic.Pointer[amendment]
	extraction     context.Context
	stopExtraction context.CancelFunc
	watch          *watcher
}

var token = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func Open(ctx context.Context, c Config) (*API, error) {
	if !token.MatchString(c.Tenant) || len(c.Reviewers) == 0 || len(c.Evaluator) == 0 || len(c.Evaluator) > evalrun.MaxBytes || c.DB == nil || c.History == nil {
		return nil, errors.New("invalid workspace configuration")
	}
	registry := c.Schemes
	// defaultScheme is the initial active scheme. In multi-scheme mode it is
	// resolved from the registry by Config.Scheme's ID alone: the configured
	// copy may carry stale or mutated bytes (name, manifest, adapter), and
	// the registry's reviewed copy is the one the workspace must serve. An
	// unknown ID is still an error. In legacy single-scheme mode there is no
	// registry to resolve from, so the configured copy is the scheme.
	defaultScheme := c.Scheme
	if len(registry.List()) == 0 {
		if c.Scheme.ID == "" || c.Scheme.Adapter == nil {
			return nil, errors.New("a scheme with a source adapter is required")
		}
		var err error
		if registry, err = scheme.NewRegistry(c.Scheme); err != nil {
			return nil, err
		}
	} else {
		for _, s := range registry.List() {
			if s.Adapter == nil {
				return nil, errors.New("a scheme with a source adapter is required")
			}
		}
		resolved, err := registry.Get(c.Scheme.ID)
		if err != nil {
			return nil, errors.New("the default scheme is not in the registry")
		}
		defaultScheme = resolved
	}
	if c.Mode != ModeReplay && c.Mode != ModeLive {
		return nil, errors.New("mode must be replay or live")
	}
	if c.Mode == ModeReplay && (c.Live.OpenCodeAPIKey != "" || c.Live.Sandcovery.APIKey != "" || c.Live.Transport != nil || c.Live.PollEvery != 0) {
		return nil, errors.New("replay mode takes no provider settings")
	}
	for id, secret := range c.Reviewers {
		if !token.MatchString(id) || len(secret) < 16 {
			return nil, errors.New("invalid reviewer configuration")
		}
	}
	// Check the whole configuration before binding the data directory.
	a := &API{mode: c.Mode, gaps: []Gap{}, tenant: c.Tenant, reviewers: maps.Clone(c.Reviewers), db: c.DB, history: c.History, evaluator: c.Evaluator, scheme: defaultScheme, runner: &impact.Runner{DB: c.DB}, root: ctx, directory: c.Directory, live: c.Live, registry: registry, states: map[string]*schemeState{}}
	if err := a.configureMCP(c.MCPTokens); err != nil {
		return nil, err
	}
	if _, err := c.DB.Writer().ExecContext(ctx, `CREATE TABLE IF NOT EXISTS workspace_tenant (singleton INTEGER PRIMARY KEY CHECK(singleton=1),tenant TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS workspace_scheme (singleton INTEGER PRIMARY KEY CHECK(singleton=1),scheme TEXT NOT NULL);`); err != nil {
		return nil, err
	}
	if err := migratePreviewOwners(ctx, c.DB); err != nil {
		return nil, err
	}
	if err := migrateExtractions(ctx, c.DB); err != nil {
		return nil, err
	}
	if err := bindMode(ctx, c); err != nil {
		return nil, err
	}
	if _, err := c.DB.Writer().ExecContext(ctx, `INSERT OR IGNORE INTO workspace_tenant VALUES(1,?)`, c.Tenant); err != nil {
		return nil, err
	}
	var tenant string
	if err := c.DB.Reader().QueryRowContext(ctx, "SELECT tenant FROM workspace_tenant").Scan(&tenant); err != nil || tenant != c.Tenant {
		return nil, errors.New("wrong workspace tenant")
	}
	if err := outreach.Init(ctx, c.DB); err != nil {
		return nil, err
	}
	// The persisted active scheme wins when this build still registers it.
	// A stored scheme this build no longer registers falls back to the
	// configured default (already resolved from the registry above), which
	// activation below overwrites: downgrade tolerance, so removing a
	// scheme cannot strand the workspace.
	initial := defaultScheme
	var stored string
	err := c.DB.Reader().QueryRowContext(ctx, "SELECT scheme FROM workspace_scheme").Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if stored != "" {
		if s, gerr := registry.Get(stored); gerr == nil {
			initial = s
		}
	}
	if c.Mode == ModeReplay {
		a.runner.Provider = &impact.ReplayProvider{}
		if err := a.runner.Recover(ctx); err != nil {
			return nil, err
		}
	} else {
		if err := a.setupSandbox(ctx, c.Live); err != nil {
			return nil, err
		}
	}
	st, err := a.buildState(ctx, initial)
	if err != nil {
		return nil, err
	}
	a.states[initial.ID] = st
	store, err := sqlitestore.Open(ctx, sqlitestore.Config{DB: c.DB})
	if err != nil {
		return nil, err
	}
	a.records = &records{Store: store, mode: a.mode, broker: stream.New(stream.Config{}), db: c.DB}
	a.jobs, err = job.Open(ctx, job.Config{Broker: stream.New(stream.Config{}), Store: a.records})
	if err != nil {
		return nil, err
	}
	if _, err := c.DB.Writer().ExecContext(ctx, `INSERT OR REPLACE INTO workspace_scheme VALUES(1,?)`, initial.ID); err != nil {
		return nil, err
	}
	if err := a.activateState(st); err != nil {
		return nil, err
	}
	a.recoverSandbox(ctx)
	return a, nil
}

// Close drains detached work before its caller closes the databases.
func (a *API) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	a.switchMu.Lock()
	a.statesMu.RLock()
	states := make([]*schemeState, 0, len(a.states))
	for _, st := range a.states {
		states = append(states, st)
	}
	a.statesMu.RUnlock()
	for _, st := range states {
		a.deactivateState(st)
	}
	a.switchMu.Unlock()
	if a.stopRecovery != nil {
		a.stopRecovery()
	}
	if a.records != nil {
		a.records.active.Wait()
	}
}

func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type endpoint func(http.ResponseWriter, *http.Request, Reviewer)
type reviewerKey struct{}

func handle(m *http.ServeMux, pattern string, h endpoint) {
	m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) { h(w, r, r.Context().Value(reviewerKey{}).(Reviewer)) })
}

func (a *API) routes() *http.ServeMux {
	m := http.NewServeMux()
	handle(m, "GET /api/workspace", a.workspace)
	handle(m, "POST /api/scheme", a.switchScheme)
	handle(m, "GET /api/review", a.review)
	handle(m, "GET /api/impact", a.impactSummary)
	handle(m, "GET /api/runs/{id}/cases/{case}", a.caseDetail)
	handle(m, "POST /api/runs/{id}/cases/{case}/clear", a.clearHold)
	handle(m, "POST /api/runs/{id}/cases/{case}/outreach", a.outreach)
	handle(m, "POST /api/runs/{id}/cases/{case}/outreach/approve", a.outreach)
	handle(m, "POST /api/approve", a.approve)
	handle(m, "GET /api/monitor", a.documents)
	handle(m, "POST /api/monitor", a.documents)
	handle(m, "POST /api/monitor/{id}/{digest}/verify", a.verifyRelease)
	handle(m, "GET /api/amendments", a.extractions)
	handle(m, "POST /api/amendments", a.extract)
	handle(m, "GET /api/diff", func(w http.ResponseWriter, r *http.Request, _ Reviewer) {
		st, ok := a.boundState(w, r)
		if !ok {
			return
		}
		if !st.hasAmendment() {
			http.Error(w, noAmendment.Error(), 404)
			return
		}
		respond(w, 200, st.current())
	})
	handle(m, "POST /api/runs", func(w http.ResponseWriter, r *http.Request, u Reviewer) {
		st, ok := a.boundState(w, r)
		if !ok {
			return
		}
		id, err := a.start(r.Context(), st, u, r.Header.Get("Idempotency-Key"))
		if err != nil {
			message := "preview unavailable"
			if gap, ok := errors.AsType[mcp.Unavailable](err); ok {
				message += ": " + gap.Error()
			}
			http.Error(w, message, 503)
			return
		}
		respond(w, 202, map[string]string{"run_id": id})
	})
	handle(m, "GET /api/runs/latest", a.run)
	handle(m, "GET /api/runs/{id}/snapshot", a.run)
	handle(m, "GET /api/runs/{id}/events", a.run)
	m.Handle("GET /", web.Handler())
	return m
}

// Handler requires HTTP Basic credentials even on the initial page, which
// allows the browser's native EventSource to reuse them without URL tokens.
// Serve only on loopback or behind a TLS terminator.
func (a *API) Handler() http.Handler {
	m := a.routes()
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		if r.URL.Path == "/mcp" {
			a.assistant.ServeHTTP(w, r)
			return
		}
		id, password, ok := r.BasicAuth()
		expected, known := a.reviewers[id]
		if !ok || !known || subtle.ConstantTimeCompare([]byte(password), []byte(expected)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="Ripple", charset="UTF-8"`)
			http.Error(w, "authentication required", 401)
			return
		}
		if r.Method == "POST" {
			if !token.MatchString(r.Header.Get("Idempotency-Key")) {
				http.Error(w, "invalid idempotency key", 400)
				return
			}
			if (r.URL.Path == "/api/runs" || r.URL.Path == "/api/monitor") && r.ContentLength != 0 {
				http.Error(w, "empty request body required", 413)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		}
		m.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), reviewerKey{}, Reviewer{Tenant: a.tenant, ID: id})))
	}))
}
