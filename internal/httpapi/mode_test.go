package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/store"
)

const providerCanary = "provider-key-canary-never-publish"

// offline counts outbound requests and refuses every one.
type offline struct{ calls atomic.Int32 }

func (o *offline) RoundTrip(*http.Request) (*http.Response, error) {
	o.calls.Add(1)
	return nil, errors.New("network disabled " + providerCanary)
}

func openMode(t *testing.T, dir, mode string, live Live) (*API, error) {
	t.Helper()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.Close() })
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a, err := Open(t.Context(), Config{Scheme: pmjay(t), DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant", Mode: mode, Live: live,
		Reviewers: map[string]string{"alice": password}, Evaluator: []byte("offline-fixture")})
	if err == nil {
		t.Cleanup(a.Close)
	}
	return a, err
}

func view(t *testing.T, s *httptest.Server) (workspaceView, string) {
	t.Helper()
	raw := request(t, s, "alice", "GET", "/api/workspace", "", "", 200)
	var v workspaceView
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		t.Fatal(err)
	}
	return v, raw
}

func TestLiveNeverSubstitutesReplay(t *testing.T) {
	net := &offline{}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: net})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	v, raw := view(t, s)
	if v.Mode != ModeLive || v.Amendment || len(v.Unavailable) != 2 {
		t.Fatal(raw)
	}
	for _, want := range []string{"OPENCODE_API_KEY is not configured", "SANDCOVERY_API_KEY is not configured"} {
		if !strings.Contains(raw, want) {
			t.Fatalf("missing %q in %s", want, raw)
		}
	}
	if net.calls.Load() != 0 {
		t.Fatal("startup contacted a provider")
	}
	if body := request(t, s, "alice", "POST", "/api/runs", "key", "", 503); !strings.Contains(body, "no reviewed amendment") {
		t.Fatal(body)
	}
	request(t, s, "alice", "GET", "/api/diff", "", "", 404)
	if body := request(t, s, "alice", "GET", "/api/impact", "", "", 404); !strings.Contains(body, "no reviewed amendment") {
		t.Fatal(body)
	}
	request(t, s, "alice", "GET", "/api/runs/latest", "", "", 404)
	request(t, s, "alice", "POST", "/api/approve", "approve", `{"run_id":"replay"}`, 409)
	if body := request(t, s, "alice", "GET", "/api/review", "", "", 200); !strings.Contains(body, `"status":"none"`) || strings.Contains(body, "pmjay") {
		t.Fatal(body)
	}
	// A failed source check is reported once, without the transport's error.
	if body := request(t, s, "alice", "POST", "/api/monitor", "check", "", 503); strings.Contains(body, providerCanary) {
		t.Fatal(body)
	}
	if net.calls.Load() != 1 {
		t.Fatalf("made %d source requests", net.calls.Load())
	}
	if docs := request(t, s, "alice", "GET", "/api/monitor", "", "", 200); !strings.Contains(docs, `"documents":[]`) || !strings.Contains(docs, `"outcome":"unavailable"`) {
		t.Fatal("live inbox holds a fixture", docs)
	}
	var rows int
	if err := a.db.Reader().QueryRow("SELECT (SELECT count(*) FROM runs)+(SELECT count(*) FROM preview_owners)+(SELECT count(*) FROM monitored_documents)").Scan(&rows); err != nil || rows != 0 {
		t.Fatal("live workspace stored a replay record", rows, err)
	}
}

func TestLiveTranslationUnavailableQueuesManual(t *testing.T) {
	net := &offline{}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: net})
	if err != nil {
		t.Fatal(err)
	}
	if net.calls.Load() != 0 || a.translator.Call == nil || len(a.translator.Resolver.Trusted) != 1 {
		t.Fatal("expected a configured, idle live translator")
	}
	if text, source := a.translator.Translate(t.Context()); text != "" || source != "manual_translation" || net.calls.Load() != 1 {
		t.Fatal("failed discovery did not queue manual translation")
	}
}

func TestLiveAssistantExplainsGaps(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &offline{}})
	if err != nil {
		t.Fatal(err)
	}
	secret := strings.Repeat("a", 32)
	if err := a.configureMCP(map[string]string{"alice": secret}); err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	session, err := sdk.NewClient(&sdk.Implementation{Name: "ripple-test", Version: "1"}, nil).Connect(t.Context(),
		&sdk.StreamableClientTransport{Endpoint: s.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(secret), Timeout: 5 * time.Second}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	none := "live workspace: " + noAmendment.Error()
	for name, c := range map[string]struct {
		args map[string]string
		want string
	}{
		"list_monitored_schemes":  {nil, `{"mode":"live","scheme":"pmjay","result":[]}`},
		"list_pending_amendments": {nil, `{"mode":"live","scheme":"pmjay","result":[]}`},
		"check_for_updates":       {nil, "live workspace: the official source could not be checked"},
		"get_amendment_diff":      {nil, none},
		"get_impact_preview":      {nil, none},
		"list_stale_decisions":    {nil, none},
		"get_policy_history":      {nil, none},
		"explain_case":            {map[string]string{"run_id": "r", "case_id": "SYN-003"}, none},
		"draft_outreach":          {map[string]string{"run_id": "r", "case_id": "SYN-003", "decision_id": "d"}, none},
	} {
		if c.args == nil {
			c.args = map[string]string{}
		}
		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: c.args})
		if err != nil {
			t.Fatal(name, err)
		}
		if text := result.Content[0].(*sdk.TextContent).Text; text != c.want || result.IsError != strings.HasPrefix(c.want, "live workspace") {
			t.Fatalf("%s: %s", name, text)
		}
	}
}

func TestLiveWithProviders(t *testing.T) {
	net := &offline{}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{OpenCodeAPIKey: providerCanary, Transport: net,
		Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: net}}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	v, raw := view(t, s)
	if len(v.Unavailable) != 0 || strings.Contains(raw, providerCanary) {
		t.Fatal(raw)
	}
	if _, ok := a.runner.Provider.(*impact.Sandcovery); !ok || net.calls.Load() != 0 {
		t.Fatal("wrong sandbox provider or an early provider call")
	}
}

// An unreachable provider must not stop the service, but nothing new may
// start while an earlier sandbox is unaccounted for.
func TestLiveUnconfirmedCleanup(t *testing.T) {
	dir := t.TempDir()
	live := Live{Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: &offline{}}}}
	a, err := openMode(t, dir, ModeLive, live)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO runs VALUES('r','b','c','e','d','2024-10-29','running','sbx_1','pending','',strftime('%Y-%m-%dT%H:%M:%SZ','now'),NULL)`,
		`INSERT INTO run_manifests(run_id,mode,binding_sha256) VALUES('r','live','x')`,
	} {
		if _, err := a.db.Writer().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	a, err = openMode(t, dir, ModeLive, live)
	if err != nil {
		t.Fatal(err)
	}
	if reason := sandboxGap(a); !strings.Contains(reason, "could not be confirmed") {
		t.Fatal("sandbox offered after failed cleanup", reason)
	}
	// Removing the key must not hide the sandbox that may still be running.
	a, err = openMode(t, dir, ModeLive, Live{})
	if err != nil {
		t.Fatal(err)
	}
	if reason := sandboxGap(a); !strings.Contains(reason, "SANDCOVERY_API_KEY") || !strings.Contains(reason, "could not be confirmed") {
		t.Fatal(reason)
	}
	// A provider that never answers must not hold up startup.
	hang := live
	hang.Sandcovery.HTTPClient = &http.Client{Transport: hanging{}}
	started := time.Now()
	a, err = openMode(t, dir, ModeLive, hang)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took > recoveryWait+3*time.Second {
		t.Fatal("startup waited for the provider", took)
	}
	if reason := sandboxGap(a); !strings.Contains(reason, "checking") {
		t.Fatal(reason)
	}
}

type hanging struct{}

func (hanging) RoundTrip(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func sandboxGap(a *API) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.runner.Provider != nil {
		return "offered"
	}
	a.gapsMu.Lock()
	defer a.gapsMu.Unlock()
	for _, g := range a.gaps {
		if g.Capability == "sandbox" {
			return g.Reason
		}
	}
	return ""
}

func TestOrphanedDataHasNoMode(t *testing.T) {
	for _, keep := range []string{"policy.doltlite", "docs"} {
		dir := t.TempDir()
		a, err := openMode(t, dir, ModeReplay, Live{})
		if err != nil {
			t.Fatal(err)
		}
		a.db.Close()
		a.history.Close()
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Name() != keep {
				if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
					t.Fatal(err)
				}
			}
		}
		for _, mode := range []string{ModeLive, ModeReplay} {
			if _, err := openMode(t, dir, mode, Live{}); err == nil || !strings.Contains(err.Error(), "mode is unknown") {
				t.Fatal(keep, mode, err)
			}
		}
	}
}

func TestInvalidSetupLeavesDirectoryUnbound(t *testing.T) {
	dir := t.TempDir()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Open(t.Context(), Config{Scheme: pmjay(t), DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant", Mode: ModeReplay,
		Reviewers: map[string]string{"alice": password}, MCPTokens: map[string]string{"alice": "weak"}, Evaluator: []byte("offline-fixture")})
	db.Close()
	h.Close()
	if err == nil {
		t.Fatal("accepted a weak token")
	}
	if _, err := openMode(t, dir, ModeLive, Live{}); err != nil {
		t.Fatal(err)
	}
}

func TestModesCannotShareData(t *testing.T) {
	for _, c := range []struct{ first, second string }{{ModeReplay, ModeLive}, {ModeLive, ModeReplay}} {
		dir := t.TempDir()
		for _, mode := range []string{c.first, c.first} {
			if _, err := openMode(t, dir, mode, Live{}); err != nil {
				t.Fatal("restart in the same mode", err)
			}
		}
		if _, err := openMode(t, dir, c.second, Live{}); err == nil || !strings.Contains(err.Error(), "belongs to "+c.first) {
			t.Fatal("opened", c.first, "data as", c.second, err)
		}
	}
	// A directory written before modes existed is a replay.
	dir := t.TempDir()
	a, err := openMode(t, dir, ModeReplay, Live{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer().Exec("DROP TABLE workspace_mode"); err != nil {
		t.Fatal(err)
	}
	if _, err := openMode(t, dir, ModeLive, Live{}); err == nil {
		t.Fatal("older replay data opened as live")
	}
}

func TestModeIsExplicit(t *testing.T) {
	for _, mode := range []string{"", "Replay", "fixture"} {
		if _, err := openMode(t, t.TempDir(), mode, Live{}); err == nil {
			t.Fatalf("accepted mode %q", mode)
		}
	}
	if _, err := openMode(t, t.TempDir(), ModeReplay, Live{OpenCodeAPIKey: providerCanary}); err == nil {
		t.Fatal("replay accepted a provider key")
	}
}
