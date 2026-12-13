package impact

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/evalrun"
)

// The tests in this file create real, billable sandboxes. They run only with
// RIPPLE_LIVE_SANDCOVERY=1, SANDCOVERY_API_KEY and RIPPLE_EVALUATOR naming a
// trusted Linux amd64 build whose digest is in RIPPLE_EVALUATOR_SHA256.

// meter counts the requests that allocate or execute, and can drop the reply
// to a create after the provider has answered it.
type meter struct {
	mu                         sync.Mutex
	creates, runs              int
	dropCreate                 bool
	created                    string
	createMS, runMS, destroyMS int64
}

func (m *meter) RoundTrip(r *http.Request) (*http.Response, error) {
	var sent []byte
	create := r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/sandboxes")
	if strings.HasSuffix(r.URL.Path, "/exec/stream") {
		sent, _ = io.ReadAll(r.Body)
		r = r.Clone(r.Context())
		r.Body = io.NopCloser(bytes.NewReader(sent))
	}
	run := bytes.Contains(sent, []byte("'./ripple-eval' 'run'"))
	m.mu.Lock()
	if create {
		m.creates++
	}
	if run {
		m.runs++
	}
	m.mu.Unlock()
	started := time.Now()
	resp, err := http.DefaultTransport.RoundTrip(r)
	took := time.Since(started).Milliseconds()
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case run:
		m.runMS = took
	case r.Method == "DELETE":
		m.destroyMS = took
	case create && err == nil:
		m.createMS = took
		body, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		var record SandboxRecord
		if readErr != nil || json.Unmarshal(body, &record) != nil {
			return nil, errors.New("unreadable create reply")
		}
		m.created = record.ID
		if m.dropCreate {
			return nil, io.ErrUnexpectedEOF
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
	}
	return resp, err
}

func liveRunner(t *testing.T, m *meter) (*Runner, *Sandcovery, Workload) {
	t.Helper()
	if os.Getenv("RIPPLE_LIVE_SANDCOVERY") != "1" {
		t.Skip("billable live check disabled")
	}
	binary, err := os.ReadFile(os.Getenv("RIPPLE_EVALUATOR"))
	if err != nil {
		t.Fatal("missing evaluator build")
	}
	w := testWorkload(t, binary)
	w.ID = "live-" + time.Now().UTC().Format("20060102T150405")
	w.SHA256[EvaluatorFile] = os.Getenv("RIPPLE_EVALUATOR_SHA256")
	r, err := NewSandcovery(operations(t), sandcovery.Config{APIKey: os.Getenv("SANDCOVERY_API_KEY"), HTTPClient: &http.Client{Transport: m}})
	if err != nil {
		t.Fatal("invalid Sandcovery setup")
	}
	p := r.Provider.(*Sandcovery)
	// Another program's live sandbox would make the evidence ambiguous.
	if n := liveCount(t, p); n != 0 {
		t.Fatalf("%d sandboxes are already running", n)
	}
	// Whatever happens, remove the one sandbox this test made.
	t.Cleanup(func() {
		m.mu.Lock()
		id := m.created
		m.mu.Unlock()
		if id == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if exists, err := p.Inspect(ctx, id); err != nil || exists {
			t.Errorf("sandbox %s needed another destroy: %v, %v", id, err, p.Destroy(ctx, id))
		}
	})
	return r, p, w
}

func liveCount(t *testing.T, p *Sandcovery) int {
	t.Helper()
	records, err := p.Sandboxes(t.Context(), time.Now().Add(-maxSandboxLife))
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, record := range records {
		if record.Live() {
			n++
		}
	}
	return n
}

// evidence is the provider's record without provider-side identifiers.
func evidence(t *testing.T, p *Sandcovery, id string) map[string]any {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "GET", p.list+"/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+p.key)
	resp, err := p.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var all map[string]any
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&all) != nil {
		t.Fatal("provider record unavailable", resp.StatusCode)
	}
	kept := map[string]any{}
	for _, name := range []string{"id", "status", "end_reason", "created_at", "started_at", "ended_at", "expires_at", "ttl_seconds", "vcpu", "memory_mib", "provider", "slug", "cost"} {
		kept[name] = all[name]
	}
	return kept
}

func report(t *testing.T, v any) {
	t.Helper()
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("evidence\n%s", data)
}

func TestLiveSandcovery(t *testing.T) {
	m := &meter{}
	r, p, w := liveRunner(t, m)

	// Run the same executable on the same bytes here first.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, EvaluatorFile), w.Evaluator, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, data := range w.Inputs {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	local := exec.CommandContext(t.Context(), "./"+EvaluatorFile, "run")
	local.Dir, local.Env = dir, []string{}
	localStart := time.Now()
	if err := local.Run(); err != nil {
		t.Fatal("offline run failed", err)
	}
	localMS := time.Since(localStart).Milliseconds()
	offline, err := os.ReadFile(filepath.Join(dir, evalrun.ResultsFile))
	if err != nil {
		t.Fatal(err)
	}

	started := time.Now()
	result, err := r.Run(t.Context(), w, nil)
	elapsed := time.Since(started).Milliseconds()
	if err != nil || result.CleanupErr != nil {
		t.Fatalf("status %s, cleanup failed %t: %v", result.Status, result.CleanupErr != nil, err)
	}
	if m.creates != 1 || m.runs != 1 {
		t.Fatalf("%d creates and %d executions", m.creates, m.runs)
	}
	var want, got evalrun.Report
	if json.Unmarshal(offline, &want) != nil || json.Unmarshal(result.Artifact, &got) != nil || want.Comparison == nil || got.Comparison == nil {
		t.Fatal("unreadable report")
	}
	if len(want.Comparison.Changes) != 200 || len(got.Comparison.Changes) != 200 {
		t.Fatal("incomplete comparison")
	}
	matched := 0
	for i, change := range want.Comparison.Changes {
		a, _ := json.Marshal(change)
		b, _ := json.Marshal(got.Comparison.Changes[i])
		if !bytes.Equal(a, b) {
			t.Errorf("verdict %d differs", i)
			continue
		}
		matched++
	}
	if digest(offline) != digest(result.Artifact) {
		t.Fatal("result digests differ")
	}
	if _, err := r.Verify(t.Context(), w, result); err != nil {
		t.Fatal(err)
	}
	status, state := cleanup(t, r, w.ID)
	open, err := r.Unresolved(t.Context())
	if err != nil || open || status != "verified" || state != "destroyed" {
		t.Fatal(status, state, open, err)
	}
	record := evidence(t, p, result.SandboxID)
	if record["status"] != "destroyed" || record["end_reason"] != "destroyed" {
		t.Error("provider has not confirmed the destroy", record["status"], record["end_reason"])
	}
	report(t, map[string]any{"run": w.ID, "sha256": w.SHA256, "result_sha256": digest(result.Artifact), "offline_sha256": digest(offline),
		"verdicts_matched": matched, "counts": got.Comparison.Counts, "creates": m.creates, "executions": m.runs,
		"milliseconds": map[string]int64{"run": elapsed, "create": m.createMS, "execute_until_stream": m.runMS, "destroy": m.destroyMS, "offline": localMS},
		"local":        map[string]string{"status": status, "cleanup": state}, "provider": record, "still_running": liveCount(t, p)})
}

// The provider answers the create and the reply is dropped here. Only the
// sandbox lifetime ends it, which is what Reconcile relies on.
func TestLiveLostCreate(t *testing.T) {
	m := &meter{dropCreate: true}
	r, p, w := liveRunner(t, m)
	if _, err := r.Run(t.Context(), w, nil); !errors.Is(err, sandcovery.ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	lost := time.Now()
	during := evidence(t, p, m.created)
	next := w
	next.ID += "-next"
	if _, err := r.Run(t.Context(), next, nil); !errors.Is(err, ErrUnresolved) {
		t.Fatal("a second sandbox was allowed", err)
	}
	if err := r.Reconcile(t.Context()); err == nil {
		t.Fatal("resolved while the sandbox was running")
	}
	for {
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(15 * time.Second):
		}
		err := r.Reconcile(t.Context())
		if err == nil {
			break
		}
		if time.Since(lost) > 7*time.Minute {
			t.Fatal("still unresolved", err)
		}
	}
	resolved := time.Since(lost).Milliseconds()
	status, state := cleanup(t, r, w.ID)
	record := evidence(t, p, m.created)
	if state != "expired" || record["status"] != "destroyed" || record["end_reason"] != "expired" || m.creates != 1 || m.runs != 0 {
		t.Error(state, record["status"], record["end_reason"], m.creates, m.runs)
	}
	report(t, map[string]any{"run": w.ID, "creates": m.creates, "executions": m.runs, "status_after_lost_reply": during["status"],
		"resolved_after_ms": resolved, "local": map[string]string{"status": status, "cleanup": state}, "provider": record, "still_running": liveCount(t, p)})
}
