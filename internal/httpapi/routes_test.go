package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/keel/job"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

const password = "synthetic-test-only"

func pmjay(t *testing.T) scheme.Scheme {
	t.Helper()
	r, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(scheme.PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func workspace(t *testing.T, dir string) (*API, *httptest.Server, func()) {
	t.Helper()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Scheme: pmjay(t), DB: db, History: h, Directory: filepath.Join(dir, "docs"), Tenant: "tenant", Reviewers: map[string]string{"alice": password, "bob": password}, Evaluator: []byte("offline-fixture"), Mode: ModeReplay}
	a, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tenant = "other"
	if _, err = Open(t.Context(), cfg); err == nil {
		t.Fatal("reused workspace across tenants")
	}
	srv := httptest.NewServer(a.Handler())
	return a, srv, func() { srv.Close(); a.Close(); db.Close(); h.Close() }
}

func request(t *testing.T, s *httptest.Server, name, method, path, key, body string, status int) string {
	t.Helper()
	req, err := http.NewRequest(method, s.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if name != "" {
		req.SetBasicAuth(name, password)
	}
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Last-Event-ID", "1")
	client := &http.Client{Timeout: 5 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != status {
		t.Fatalf("%s got %d %s %v", path, res.StatusCode, b, err)
	}
	return string(b)
}

func TestScopedReplay(t *testing.T) {
	dir := t.TempDir()
	a, s, closeFirst := workspace(t, dir)
	request(t, s, "", "GET", "/api/diff", "", "", 401)
	request(t, s, "alice", "GET", "/api/diff", "", "", 200)
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)
	request(t, s, "alice", "POST", "/api/runs", "", "", 400)
	request(t, s, "alice", "POST", "/api/runs", "key", "{}", 413)
	start := func() string { return request(t, s, "alice", "POST", "/api/runs", "key", "", 202) }
	first := start()
	if first != start() {
		t.Fatal("duplicate allocation")
	}
	var run Snapshot
	if err := json.Unmarshal([]byte(first), &run); err != nil || run.RunID == "" {
		t.Fatalf("bad response %s", first)
	}
	path := "/api/runs/" + run.RunID
	for _, url := range []string{path + "/events", path + "/snapshot", "/api/runs/latest"} {
		request(t, s, "bob", "GET", url, "", "", 404)
	}
	check := func() {
		events := request(t, s, "alice", "GET", path+"/events", "", "", 200)
		if strings.Count(events, "event: reset") != 1 || strings.Count(events, "event: done") != 1 || strings.Contains(events, "SYN-") || strings.Contains(events, "sandbox_id") {
			t.Fatalf("unsafe or incomplete events %q", events)
		}
		last := 0
		for line := range strings.SplitSeq(events, "\n") {
			if !strings.HasPrefix(line, "data: ") || line == "data: {}" {
				continue
			}
			var event Snapshot
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event); err != nil || event.Revision <= last || event.RunID != run.RunID {
				t.Fatalf("out-of-order event %s", line)
			}
			last = event.Revision
		}
		raw := request(t, s, "alice", "GET", path+"/snapshot", "", "", 200)
		var result Snapshot
		if json.Unmarshal([]byte(raw), &result) != nil || result.RunID != run.RunID || result.Status != "done" || result.Revision != 6 || result.Counts["newly_eligible"] != 50 {
			t.Fatalf("snapshot %s", raw)
		}
		if raw != request(t, s, "alice", "GET", "/api/runs/latest", "", "", 200) {
			t.Fatal("inconsistent latest")
		}
	}
	check()
	// Simulate an abrupt shutdown after the last durable progress write.
	interrupted := job.Record{ID: "orphan", RootID: "orphan", Attempt: 1, Kind: "default", Status: job.StatusRunning, UpdatedAt: time.Now(), Progress: job.Progress{Stage: "running"}}
	if err := a.records.Create(t.Context(), interrupted); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer().Exec("INSERT INTO preview_owners(id,tenant,reviewer,request_key,scheme) VALUES ('orphan','tenant','bob','key','pmjay')"); err != nil {
		t.Fatal(err)
	}
	closeFirst()
	_, s, closeSecond := workspace(t, dir)
	defer closeSecond()
	if first != start() {
		t.Fatal("lost key after restart")
	}
	check()
	if events := request(t, s, "bob", "GET", "/api/runs/orphan/events", "", "", 200); strings.Count(events, "event: interrupted") != 1 || !strings.Contains(events, `"revision":6`) {
		t.Fatal(events)
	}
}
