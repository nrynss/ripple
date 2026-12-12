// Package httpapi serves one tenant's workspace in either live or replay mode.
package httpapi

import (
	"context"
	"crypto/subtle"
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
	// Scheme comes from a scheme.Registry and has no default.
	Scheme scheme.Scheme
}

type API struct {
	mode           string
	gapsMu         sync.Mutex // approval can hold mu for a long time
	gaps           []Gap
	sandbox        sandbox.Provider
	stopRecovery   context.CancelFunc
	extractor      agent.Client
	archive        documents.Archive
	extraction     context.Context
	stopExtraction context.CancelFunc
	translator     outreach.Translator
	assistant      http.Handler
	tenant         string
	reviewers      map[string]string
	db             *sqlite.DB
	history        *history.Store
	monitor        *monitor.Monitor
	amendment      atomic.Pointer[amendment]
	evaluator      []byte
	scheme         scheme.Scheme
	runner         *impact.Runner
	records        *records
	jobs           *job.Runner
	mu             sync.Mutex
	closed         bool
}

var token = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,128}$`)

func Open(ctx context.Context, c Config) (*API, error) {
	if !token.MatchString(c.Tenant) || len(c.Reviewers) == 0 || len(c.Evaluator) == 0 || len(c.Evaluator) > evalrun.MaxBytes || c.DB == nil || c.History == nil {
		return nil, errors.New("invalid workspace configuration")
	}
	if c.Scheme.ID == "" || c.Scheme.Adapter == nil {
		return nil, errors.New("a scheme with a source adapter is required")
	}
	if c.Mode != ModeReplay && c.Mode != ModeLive {
		return nil, errors.New("mode must be replay or live")
	}
	if c.Mode == ModeReplay && (c.Live.OpenCodeAPIKey != "" || c.Live.Sandcovery.APIKey != "" || c.Live.Transport != nil) {
		return nil, errors.New("replay mode takes no provider settings")
	}
	for id, secret := range c.Reviewers {
		if !token.MatchString(id) || len(secret) < 16 {
			return nil, errors.New("invalid reviewer configuration")
		}
	}
	// Check the whole configuration before binding the data directory.
	a := &API{mode: c.Mode, gaps: []Gap{}, tenant: c.Tenant, reviewers: maps.Clone(c.Reviewers), db: c.DB, history: c.History, evaluator: c.Evaluator, scheme: c.Scheme, runner: &impact.Runner{DB: c.DB}}
	c.History.Trust(c.Scheme.ID, c.Scheme.SuiteSHA256)
	if err := a.configureMCP(c.MCPTokens); err != nil {
		return nil, err
	}
	if _, err := c.DB.Writer().ExecContext(ctx, `CREATE TABLE IF NOT EXISTS workspace_tenant (singleton INTEGER PRIMARY KEY CHECK(singleton=1),tenant TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS preview_owners (id TEXT PRIMARY KEY NOT NULL,tenant TEXT NOT NULL,reviewer TEXT NOT NULL,request_key TEXT NOT NULL,UNIQUE(tenant,reviewer,request_key));`); err != nil {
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
	prepare := func() error { return a.prepareLive(ctx, c.Directory, c.Live) }
	if c.Mode == ModeReplay {
		prepare = func() error { return a.prepareReplay(ctx, c.Directory) }
	}
	if err := prepare(); err != nil {
		return nil, err
	}
	store, err := sqlitestore.Open(ctx, sqlitestore.Config{DB: c.DB})
	if err != nil {
		return nil, err
	}
	a.records = &records{Store: store, mode: a.mode, broker: stream.New(stream.Config{})}
	a.jobs, err = job.Open(ctx, job.Config{Broker: stream.New(stream.Config{}), Store: a.records})
	if err != nil {
		return nil, err
	}
	if c.Mode == ModeLive {
		if err := a.openExtraction(ctx); err != nil {
			return nil, err
		}
	}
	a.recoverSandbox(ctx)
	return a, nil
}

// Close drains detached work before its caller closes the databases.
func (a *API) Close() {
	a.mu.Lock()
	a.closed = true
	a.mu.Unlock()
	if a.stopExtraction != nil {
		a.stopExtraction()
	}
	if a.stopRecovery != nil {
		a.stopRecovery()
	}
	a.records.active.Wait()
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
	handle(m, "GET /api/review", a.review)
	handle(m, "GET /api/impact", a.impactSummary)
	handle(m, "GET /api/runs/{id}/cases/{case}", a.caseDetail)
	handle(m, "POST /api/runs/{id}/cases/{case}/clear", a.clearHold)
	handle(m, "POST /api/runs/{id}/cases/{case}/outreach", a.outreach)
	handle(m, "POST /api/runs/{id}/cases/{case}/outreach/approve", a.outreach)
	handle(m, "POST /api/approve", a.approve)
	handle(m, "GET /api/monitor", a.documents)
	handle(m, "POST /api/monitor", a.documents)
	handle(m, "GET /api/amendments", a.extractions)
	handle(m, "POST /api/amendments", a.extract)
	handle(m, "GET /api/diff", func(w http.ResponseWriter, r *http.Request, _ Reviewer) {
		if !a.hasAmendment() {
			http.Error(w, noAmendment.Error(), 404)
			return
		}
		respond(w, 200, a.current())
	})
	handle(m, "POST /api/runs", func(w http.ResponseWriter, r *http.Request, u Reviewer) {
		id, err := a.start(r.Context(), u, r.Header.Get("Idempotency-Key"))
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

func (a *API) documents(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	if r.Method == "POST" {
		if _, err := a.monitor.Refresh(r.Context()); err != nil {
			http.Error(w, "monitor unavailable", 503)
			return
		}
	}
	docs, err := a.monitor.History(r.Context())
	if err != nil {
		http.Error(w, "monitor unavailable", 503)
		return
	}
	respond(w, 200, docs)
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
