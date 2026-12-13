package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

func multiWorkspace(t *testing.T, dir string) (*API, *httptest.Server, func()) {
	t.Helper()
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	pmjayScheme, err := registry.Get(scheme.PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Scheme: pmjayScheme, Schemes: registry, DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant",
		Reviewers: map[string]string{"alice": password, "bob": password}, MCPTokens: map[string]string{"alice": strings.Repeat("a", 32)},
		Evaluator: []byte("offline-fixture"), Mode: ModeReplay}
	a, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	return a, srv, func() { srv.Close(); a.Close(); db.Close(); h.Close() }
}

// liveMultiWorkspace is multiWorkspace in live mode: both schemes built
// against the fake official/model transport, so extraction starts and
// release verification exercise the live watcher/extraction contexts.
func liveMultiWorkspace(t *testing.T, dir string) (*API, *httptest.Server, func()) {
	t.Helper()
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	pmjayScheme, err := registry.Get(scheme.PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	o := &official{text: quote}
	cfg := Config{Scheme: pmjayScheme, Schemes: registry, DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant",
		Reviewers: map[string]string{"alice": password, "bob": password}, MCPTokens: map[string]string{"alice": strings.Repeat("a", 32)},
		Evaluator: []byte("offline-fixture"), Mode: ModeLive,
		Live: Live{OpenCodeAPIKey: providerCanary, Transport: o, Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: &cloud{}}}}}
	a, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(a.Handler())
	return a, srv, func() { srv.Close(); a.Close(); db.Close(); h.Close() }
}

func switchTo(t *testing.T, s *httptest.Server, id string, status int) string {
	t.Helper()
	return request(t, s, "alice", "POST", "/api/scheme", "switch", `{"scheme":"`+id+`"}`, status)
}

func startRun(t *testing.T, s *httptest.Server, key string) Snapshot {
	t.Helper()
	var snap Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", key, "", 202)), &snap); err != nil || snap.RunID == "" {
		t.Fatalf("start: %v", err)
	}
	return snap
}

func awaitRun(t *testing.T, s *httptest.Server, id string) string {
	t.Helper()
	return request(t, s, "alice", "GET", "/api/runs/"+id+"/events", "", "", 200)
}

func snapshotOf(t *testing.T, s *httptest.Server, path string) Snapshot {
	t.Helper()
	var snap Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", path, "", "", 200)), &snap); err != nil {
		t.Fatalf("snapshot %s: %v", path, err)
	}
	return snap
}

func reviewOf(t *testing.T, s *httptest.Server, path string) reviewState {
	t.Helper()
	var state reviewState
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", path, "", "", 200)), &state); err != nil {
		t.Fatalf("review %s: %v", path, err)
	}
	return state
}

func TestMultiSchemeSwitchAndWorkspace(t *testing.T) {
	// Registry.List is sorted by ID for deterministic views.
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	listed := registry.List()
	if len(listed) != 2 || listed[0].ID != scheme.Ireland || listed[1].ID != scheme.PMJAY {
		t.Fatalf("registry list %+v", listed)
	}

	a, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()
	_ = a
	v, raw := view(t, s)
	if v.Scheme != scheme.PMJAY || v.Name != "AB PM-JAY" || v.Jurisdiction != "IN" || v.EvaluationDate != "2024-10-29" {
		t.Fatalf("default workspace %s", raw)
	}
	if len(v.Schemes) != 2 || v.Schemes[0].ID != scheme.Ireland || v.Schemes[0].Jurisdiction != "IE" || v.Schemes[0].EvaluationDate != "2023-08-11" ||
		v.Schemes[1].ID != scheme.PMJAY || v.Schemes[1].Jurisdiction != "IN" || v.Schemes[1].EvaluationDate != "2024-10-29" {
		t.Fatalf("scheme list %s", raw)
	}
	if !v.Amendment {
		t.Fatalf("replay amendment missing %s", raw)
	}
	before := reviewOf(t, s, "/api/review")
	if before.Candidate.Scheme != scheme.PMJAY {
		t.Fatalf("default candidate %q", before.Candidate.Scheme)
	}

	var switched workspaceView
	if err := json.Unmarshal([]byte(switchTo(t, s, scheme.Ireland, 200)), &switched); err != nil {
		t.Fatal(err)
	}
	if switched.Scheme != scheme.Ireland || switched.Name != "Ireland GP Visit Card (children)" || switched.Jurisdiction != "IE" || switched.EvaluationDate != "2023-08-11" || !switched.Amendment {
		t.Fatalf("switched view %+v", switched)
	}
	if v, _ := view(t, s); v.Scheme != scheme.Ireland {
		t.Fatalf("workspace after switch %+v", v)
	}
	request(t, s, "alice", "GET", "/api/workspace?scheme=ireland", "", "", 200)
	ie := reviewOf(t, s, "/api/review?scheme=ireland")
	if ie.Candidate.Scheme != scheme.Ireland || !strings.Contains(string(ie.Candidate.NewPolicy), "2023-08-11") {
		t.Fatalf("ie candidate %+v", ie.Candidate)
	}

	switchTo(t, s, "nowhere", 400)
	if v, _ := view(t, s); v.Scheme != scheme.Ireland {
		t.Fatalf("unknown switch moved the workspace %+v", v)
	}
	switchTo(t, s, scheme.Ireland, 200) // same scheme is a no-op

	switchTo(t, s, scheme.PMJAY, 200)
	after := reviewOf(t, s, "/api/review")
	if after.Candidate.CandidateCommit != before.Candidate.CandidateCommit || after.Candidate.BaseCommit != before.Candidate.BaseCommit {
		t.Fatal("pmjay candidate changed across a switch round trip")
	}
}

func TestSchemeStaleGuardAndLegacy(t *testing.T) {
	_, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()
	switchTo(t, s, scheme.Ireland, 200)

	body := request(t, s, "alice", "GET", "/api/review?scheme=pmjay", "", "", 409)
	if strings.TrimSpace(body) != "scheme mismatch: this workspace is serving ireland" {
		t.Fatalf("stale guard body %q", body)
	}
	request(t, s, "alice", "POST", "/api/runs?scheme=pmjay", "stale", "", 409)
	request(t, s, "alice", "GET", "/api/runs/latest", "", "", 404) // the stale start sent no job
	if raw := request(t, s, "alice", "GET", "/api/review", "", "", 200); !strings.Contains(raw, `"scheme":"ireland"`) {
		t.Fatalf("unguarded review serves the active scheme: %s", raw)
	}

	// Legacy single-scheme mode: the configured scheme is the only scheme.
	_, ls, lstop := workspace(t, t.TempDir())
	defer lstop()
	v, raw := view(t, ls)
	if v.Scheme != scheme.PMJAY || len(v.Schemes) != 1 || v.Schemes[0].ID != scheme.PMJAY {
		t.Fatalf("legacy workspace %s", raw)
	}
	request(t, ls, "alice", "GET", "/api/workspace?scheme=pmjay", "", "", 200)
	body = request(t, ls, "alice", "GET", "/api/workspace?scheme=ireland", "", "", 409)
	if strings.TrimSpace(body) != "scheme mismatch: this workspace is serving pmjay" {
		t.Fatalf("legacy guard body %q", body)
	}
	switchTo(t, ls, scheme.Ireland, 400)
}

func changedCase(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var answers []struct {
		ID    string `json:"id"`
		Group string `json:"group"`
	}
	if err := json.Unmarshal(data, &answers); err != nil {
		t.Fatal(err)
	}
	for _, a := range answers {
		if a.Group == "newly_eligible" {
			return a.ID
		}
	}
	t.Fatal("no newly eligible case in", path)
	return ""
}

func TestSchemeRunIsolation(t *testing.T) {
	_, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()

	first := startRun(t, s, "key")
	awaitRun(t, s, first.RunID)
	snap := snapshotOf(t, s, "/api/runs/"+first.RunID+"/snapshot")
	if snap.Scheme != scheme.PMJAY || snap.Counts["newly_eligible"] != 50 {
		t.Fatalf("pmjay snapshot %+v", snap)
	}

	switchTo(t, s, scheme.Ireland, 200)
	second := startRun(t, s, "key") // the same key under the other scheme
	if second.RunID == first.RunID {
		t.Fatal("idempotency key collided across schemes")
	}
	awaitRun(t, s, second.RunID)
	snap = snapshotOf(t, s, "/api/runs/"+second.RunID+"/snapshot")
	if snap.Scheme != scheme.Ireland || snap.Counts["newly_eligible"] != 98 {
		t.Fatalf("ie snapshot %+v", snap)
	}

	// The PM-JAY run is invisible while Ireland is active, guarded or not.
	request(t, s, "alice", "GET", "/api/runs/"+first.RunID+"/snapshot", "", "", 404)
	body := request(t, s, "alice", "GET", "/api/runs/"+first.RunID+"/snapshot?scheme=pmjay", "", "", 409)
	if strings.TrimSpace(body) != "scheme mismatch: this workspace is serving ireland" {
		t.Fatalf("stale snapshot body %q", body)
	}
	ieCase := changedCase(t, filepath.Join("..", "..", "testdata", "cases", "ireland", "answers.json"))
	pmjayCase := changedCase(t, filepath.Join("..", "..", "testdata", "cases", "answers.json"))
	request(t, s, "alice", "GET", "/api/runs/"+second.RunID+"/cases/"+pmjayCase, "", "", 404)

	switchTo(t, s, scheme.PMJAY, 200)
	snap = snapshotOf(t, s, "/api/runs/"+first.RunID+"/snapshot")
	if snap.Scheme != scheme.PMJAY || snap.Counts["newly_eligible"] != 50 {
		t.Fatalf("pmjay snapshot after switch back %+v", snap)
	}
	if latest := snapshotOf(t, s, "/api/runs/latest"); latest.RunID != first.RunID {
		t.Fatalf("latest after switch back %+v, want %s", latest, first.RunID)
	}
	request(t, s, "alice", "GET", "/api/runs/"+first.RunID+"/cases/"+ieCase, "", "", 404)
}

type gateProvider struct {
	impact.ReplayProvider
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *gateProvider) Exec(ctx context.Context, id string, req sandbox.ExecRequest, stdout, stderr io.Writer) (int, error) {
	g.once.Do(func() { close(g.entered) })
	select {
	case <-g.release:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return g.ReplayProvider.Exec(ctx, id, req, stdout, stderr)
}

func TestSwitchDuringPendingRun(t *testing.T) {
	a, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()
	gate := &gateProvider{entered: make(chan struct{}), release: make(chan struct{})}
	a.runner.Provider = gate

	run := startRun(t, s, "pending")
	select {
	case <-gate.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("run never reached the provider")
	}

	switchTo(t, s, scheme.Ireland, 200)
	request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/snapshot", "", "", 404)
	body := request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/events?scheme=pmjay", "", "", 409)
	if strings.TrimSpace(body) != "scheme mismatch: this workspace is serving ireland" {
		t.Fatalf("stale stream body %q", body)
	}
	var ieView impactView
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/impact", "", "", 200)), &ieView); err != nil {
		t.Fatal(err)
	}
	if ieView.RunID != "" {
		t.Fatalf("ie impact borrowed the pmjay run: %+v", ieView)
	}

	close(gate.release)
	switchTo(t, s, scheme.PMJAY, 200)
	events := awaitRun(t, s, run.RunID) // reconnect after switch-back replays the terminal event
	if !strings.Contains(events, "event: done") || !strings.Contains(events, `"scheme":"pmjay"`) {
		t.Fatalf("reconnected stream %q", events)
	}
	snap := snapshotOf(t, s, "/api/runs/"+run.RunID+"/snapshot")
	if snap.Status != "done" || snap.Scheme != scheme.PMJAY || snap.Counts["newly_eligible"] != 50 {
		t.Fatalf("pending run after switch %+v", snap)
	}
}

func TestCrossSchemeApprovalRefused(t *testing.T) {
	_, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()

	run := startRun(t, s, "approve-me")
	awaitRun(t, s, run.RunID)
	c := reviewOf(t, s, "/api/review").Candidate
	req := history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit}
	body, _ := json.Marshal(req)

	switchTo(t, s, scheme.Ireland, 200)
	request(t, s, "alice", "POST", "/api/approve", "accept", string(body), 409)
	// Even with Ireland's own latest run, another scheme's candidate is refused.
	ieRun := startRun(t, s, "ie-approve")
	awaitRun(t, s, ieRun.RunID)
	stale := req
	stale.RunID = ieRun.RunID
	staleBody, _ := json.Marshal(stale)
	request(t, s, "alice", "POST", "/api/approve", "accept", string(staleBody), 409)

	switchTo(t, s, scheme.PMJAY, 200)
	request(t, s, "alice", "POST", "/api/approve", "accept", string(body), 200)
	if state := reviewOf(t, s, "/api/review"); state.Status != "active" {
		t.Fatalf("pmjay approval did not land: %s", state.Status)
	}
	if v, _ := view(t, s); !v.Approved {
		t.Fatalf("pmjay workspace not approved %+v", v)
	}
	switchTo(t, s, scheme.Ireland, 200)
	if v, _ := view(t, s); v.Approved {
		t.Fatalf("ireland borrowed the pmjay approval %+v", v)
	}
}

func TestMCPSchemeContext(t *testing.T) {
	_, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()
	run := startRun(t, s, "mcp-run")
	awaitRun(t, s, run.RunID)

	secret := strings.Repeat("a", 32)
	client := sdk.NewClient(&sdk.Implementation{Name: "ripple-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: s.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(secret), Timeout: 5 * time.Second}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args map[string]string) (string, bool) {
		t.Helper()
		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(name, err)
		}
		return result.Content[0].(*sdk.TextContent).Text, result.IsError
	}
	type envelope struct {
		Mode   string   `json:"mode"`
		Scheme string   `json:"scheme"`
		Result []string `json:"result"`
	}

	switchTo(t, s, scheme.Ireland, 200)
	text, isErr := call("list_monitored_schemes", map[string]string{})
	if isErr {
		t.Fatalf("list schemes: %s", text)
	}
	var env envelope
	if err := json.Unmarshal([]byte(text), &env); err != nil {
		t.Fatal(err)
	}
	if env.Scheme != scheme.Ireland || len(env.Result) != 2 || env.Result[0] != scheme.Ireland || env.Result[1] != scheme.PMJAY {
		t.Fatalf("envelope after switch %+v (%s)", env, text)
	}
	if _, isErr := call("get_impact_preview", map[string]string{}); !isErr {
		t.Fatal("ie preview borrowed the pmjay run")
	}
	if _, isErr := call("explain_case", map[string]string{"run_id": run.RunID, "case_id": "SYN-003"}); !isErr {
		t.Fatal("ie context explained a pmjay case")
	}

	switchTo(t, s, scheme.PMJAY, 200)
	text, isErr = call("get_impact_preview", map[string]string{})
	if isErr || !strings.Contains(text, `"scheme":"pmjay"`) || !strings.Contains(text, run.RunID) {
		t.Fatalf("pmjay preview after switch back: error=%v %s", isErr, text)
	}
	if _, isErr := call("explain_case", map[string]string{"run_id": run.RunID, "case_id": "SYN-003"}); isErr {
		t.Fatal("pmjay explain refused its own case")
	}
}

func TestSchemeInboxFilter(t *testing.T) {
	_, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()
	const slug = "minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7"
	docsOf := func() []sourceDocument {
		var v sourceView
		if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/monitor", "", "", 200)), &v); err != nil {
			t.Fatal(err)
		}
		return v.Documents
	}
	if docs := docsOf(); len(docs) != 1 || docs[0].ID != "2069177" {
		t.Fatalf("pmjay inbox %+v", docs)
	}
	switchTo(t, s, scheme.Ireland, 200)
	if docs := docsOf(); len(docs) != 1 || docs[0].ID != slug {
		t.Fatalf("ie inbox %+v", docs)
	}
	switchTo(t, s, scheme.PMJAY, 200)
	if docs := docsOf(); len(docs) != 1 || docs[0].ID != "2069177" {
		t.Fatalf("pmjay inbox after switch back %+v", docs)
	}
}

func TestSchemeStorageMigration(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// The exact pre-#68 schemas, with one row each.
	for _, stmt := range []string{
		`CREATE TABLE preview_owners (id TEXT PRIMARY KEY NOT NULL,tenant TEXT NOT NULL,reviewer TEXT NOT NULL,request_key TEXT NOT NULL,UNIQUE(tenant,reviewer,request_key))`,
		`INSERT INTO preview_owners VALUES ('run-old','tenant','alice','key1')`,
		`CREATE TABLE extractions (
 id TEXT PRIMARY KEY NOT NULL, reviewer TEXT NOT NULL, request_key TEXT NOT NULL,
 release_id TEXT NOT NULL, effective_from TEXT NOT NULL,
 status TEXT NOT NULL, stage TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
 source_sha256 TEXT NOT NULL DEFAULT '', candidate_json TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '',
 UNIQUE(reviewer,request_key))`,
		`INSERT INTO extractions(id,reviewer,request_key,release_id,effective_from,status,stage,started_at) VALUES ('ext-old','alice','key1','2069177','2024-10-29','reviewed','proposal','2026-01-01T00:00:00Z')`,
	} {
		if _, err := db.Writer().Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	pmjayScheme, err := registry.Get(scheme.PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	a, err := Open(t.Context(), Config{Scheme: pmjayScheme, Schemes: registry, DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant",
		Reviewers: map[string]string{"alice": password}, Evaluator: []byte("offline-fixture"), Mode: ModeReplay})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer func() { s.Close(); a.Close() }()

	schemeOf := func(query string) string {
		var got string
		if err := db.Reader().QueryRow(query).Scan(&got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	if got := schemeOf(`SELECT scheme FROM preview_owners WHERE id='run-old'`); got != scheme.PMJAY {
		t.Fatalf("migrated owner scheme %q", got)
	}
	if got := schemeOf(`SELECT scheme FROM extractions WHERE id='ext-old'`); got != scheme.PMJAY {
		t.Fatalf("migrated extraction scheme %q", got)
	}

	switchTo(t, s, scheme.Ireland, 200)
	run := startRun(t, s, "key1") // the migrated key is insertable under Ireland
	if run.RunID == "run-old" {
		t.Fatal("ireland start returned the migrated pmjay row")
	}
	awaitRun(t, s, run.RunID)
	var schemes []string
	rows, err := db.Reader().Query(`SELECT scheme FROM preview_owners WHERE request_key='key1' ORDER BY scheme`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var got string
		if err := rows.Scan(&got); err != nil {
			t.Fatal(err)
		}
		schemes = append(schemes, got)
	}
	if len(schemes) != 2 || schemes[0] != scheme.Ireland || schemes[1] != scheme.PMJAY {
		t.Fatalf("owners for key1 after migration %+v", schemes)
	}
}

// TestConcurrentSwitchWithBoundRequests is the regression test for the
// activation-ordering race: a request binding to a scheme in the window
// between publishing it active and starting its poller/extraction watcher
// used to dereference a nil (first activation) or stale cancelled
// (switch-back) context, and a running extraction re-read the state's
// extraction context while a switch-back replaced it. Hammering the verify
// endpoint (st.watch.ctx) and amendment extraction starts (st.extractionCtx)
// from goroutines while the main goroutine switches schemes repeatedly must
// produce only ordinary statuses: no dropped connections (handler panic),
// no 500s, and no data race under -race.
func TestConcurrentSwitchWithBoundRequests(t *testing.T) {
	_, s, stop := liveMultiWorkspace(t, t.TempDir())
	defer stop()

	var verifyBad, amendBad, served atomic.Int32
	var wg sync.WaitGroup
	stopHammer := make(chan struct{})
	hammer := func(name, path, body string, allowed map[int]bool, bad *atomic.Int32) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			client := &http.Client{Timeout: 5 * time.Second}
			for i := 0; ; i++ {
				select {
				case <-stopHammer:
					return
				default:
				}
				req, err := http.NewRequest("POST", s.URL+path, strings.NewReader(body))
				if err != nil {
					bad.Add(1)
					return
				}
				req.SetBasicAuth("alice", password)
				req.Header.Set("Idempotency-Key", fmt.Sprintf("%s-%d", name, i))
				res, err := client.Do(req)
				if err != nil {
					// A handler panic drops the connection; net/http recovers
					// per-connection, so this is how a nil watcher shows up.
					bad.Add(1)
					continue
				}
				_, _ = io.Copy(io.Discard, res.Body)
				res.Body.Close()
				served.Add(1)
				if !allowed[res.StatusCode] {
					bad.Add(1)
				}
			}
		}()
	}
	// Verify dereferences the bound state's watcher context before looking
	// the release up; a missing digest is an ordinary 404 (429 while a
	// concurrent verify holds the single allowance).
	hammer("verify", "/api/monitor/123/"+strings.Repeat("0", 64)+"/verify", "",
		map[int]bool{404: true, 429: true}, &verifyBad)
	// Extraction starts capture the bound state's extraction context for the
	// goroutine. PM-JAY accepts the release (202, then 409 while busy or
	// once decided); Ireland refuses the PIB-shaped ID (400).
	hammer("amend", "/api/amendments", ask,
		map[int]bool{202: true, 400: true, 409: true}, &amendBad)

	ids := []string{scheme.Ireland, scheme.PMJAY}
	for i := range 16 {
		switchTo(t, s, ids[i%2], 200)
	}
	close(stopHammer)
	wg.Wait()
	if n := verifyBad.Load(); n != 0 {
		t.Fatalf("verify hammer saw %d panic/error/unexpected responses", n)
	}
	if n := amendBad.Load(); n != 0 {
		t.Fatalf("amendment hammer saw %d panic/error/unexpected responses", n)
	}
	if n := served.Load(); n < 10 {
		t.Fatalf("hammer only served %d requests; too few to exercise the race", n)
	}
	switchTo(t, s, scheme.PMJAY, 200)
	if v, _ := view(t, s); v.Scheme != scheme.PMJAY {
		t.Fatalf("workspace after hammering %+v", v)
	}
}

func TestSchemeChoicePersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	_, s, stop := multiWorkspace(t, dir)
	switchTo(t, s, scheme.Ireland, 200)
	stop()

	_, s2, stop2 := multiWorkspace(t, dir)
	defer stop2()
	if v, _ := view(t, s2); v.Scheme != scheme.Ireland {
		t.Fatalf("restarted workspace scheme %+v, want ireland", v)
	}
	if state := reviewOf(t, s2, "/api/review"); state.Candidate.Scheme != scheme.Ireland {
		t.Fatalf("restarted candidate %q", state.Candidate.Scheme)
	}
}
