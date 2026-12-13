package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
)

// lostCreate accepts every create and loses the reply.
type lostCreate struct {
	creates atomic.Int32
	status  atomic.Value
}

func (l *lostCreate) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method == "POST" {
		l.creates.Add(1)
		return nil, io.ErrUnexpectedEOF
	}
	if r.Method != "GET" {
		return nil, errors.New("unexpected " + r.Method)
	}
	body := `{"data":[{"id":"sbx_lost","status":"` + l.status.Load().(string) + `","created_at":"` + time.Now().UTC().Format(time.RFC3339) + `"}],"next_cursor":null}`
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// amend gives a live workspace the archived amendment to preview.
func amend(t *testing.T, a *API) {
	t.Helper()
	read := func(name string) []byte {
		data, err := ripple.Replay.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	a.cases = read("testdata/cases/cases.json")
	a.amendment.Store(&amendment{candidate: history.Candidate{BaseCommit: "base", CandidateCommit: "candidate", OldPolicy: read("testdata/rules/old-policy.json"),
		NewPolicy: read("testdata/rules/new-policy.json"), Tests: read("internal/evalrun/testdata/tests.json")}})
}

func waitGap(t *testing.T, a *API, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if strings.Contains(sandboxGap(a), want) {
			return
		}
	}
	t.Fatalf("sandbox is %q, want %q", sandboxGap(a), want)
}

// Losing a create reply withdraws the sandbox from the running service, keeps
// it withdrawn across a restart and returns it only on provider evidence.
func TestLostSandboxBlocksUntilAccountedFor(t *testing.T) {
	old := recoveryRetry
	recoveryRetry = 20 * time.Millisecond
	t.Cleanup(func() { recoveryRetry = old })

	dir, net := t.TempDir(), &lostCreate{}
	net.status.Store("running")
	live := Live{Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: net}}}
	a, err := openMode(t, dir, ModeLive, live)
	if err != nil {
		t.Fatal(err)
	}
	waitGap(t, a, "offered")
	amend(t, a)
	s := httptest.NewServer(a.Handler())
	defer s.Close()

	// The store refuses the ending at first, which must not hide the loss.
	if _, err := a.db.Writer().Exec(`CREATE TRIGGER refuse BEFORE UPDATE OF finished_at ON runs BEGIN SELECT RAISE(ABORT,'refused'); END`); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", "/api/runs", "first", "", 202)
	waitGap(t, a, "could not be confirmed")
	time.Sleep(10 * recoveryRetry)
	waitGap(t, a, "could not be confirmed")
	if _, err := a.db.Writer().Exec("DROP TRIGGER refuse"); err != nil {
		t.Fatal(err)
	}
	if body := request(t, s, "alice", "POST", "/api/runs", "second", "", 503); !strings.Contains(body, "sandbox is not available") {
		t.Fatal(body)
	}
	a.Close()

	a, err = openMode(t, dir, ModeLive, live)
	if err != nil {
		t.Fatal(err)
	}
	waitGap(t, a, "could not be confirmed")
	// The lifetime has passed, but the provider still lists a sandbox.
	if _, err := a.db.Writer().Exec("UPDATE runs SET finished_at='2026-01-01T00:00:00Z'"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * recoveryRetry)
	if gap := sandboxGap(a); !strings.Contains(gap, "could not be confirmed") {
		t.Fatal(gap)
	}
	// No restart is needed once the provider shows that it ended.
	net.status.Store("destroyed")
	waitGap(t, a, "offered")
	if net.creates.Load() != 1 {
		t.Fatal("created", net.creates.Load())
	}
}

// secondLost runs the first sandbox and loses the reply to the second create.
type secondLost struct {
	replay            impact.ReplayProvider
	creates, destroys atomic.Int32
	running, release  chan struct{}
	id                atomic.Value
}

func (f *secondLost) RoundTrip(r *http.Request) (*http.Response, error) {
	answer := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	const exit = "data: {\"type\":\"exit\",\"exit_code\":0}\n\n"
	ctx, path := r.Context(), r.URL.Query().Get("path")
	id, _ := f.id.Load().(string)
	switch {
	case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/sandboxes"):
		if f.creates.Add(1) > 1 {
			return nil, io.ErrUnexpectedEOF
		}
		id, err := f.replay.Create(ctx, sandbox.CreateSpec{TTL: time.Minute})
		f.id.Store(id)
		if err != nil {
			return nil, err
		}
		return answer(`{"id":"` + id + `","status":"running"}`)
	case r.Method == "PUT":
		if err := f.replay.Put(ctx, id, path, r.Body, path == impact.EvaluatorFile); err != nil {
			return nil, err
		}
		return answer("{}")
	case strings.HasSuffix(r.URL.Path, "/exec/stream"):
		if body, _ := io.ReadAll(r.Body); strings.Contains(string(body), "chmod") {
			return answer(exit)
		}
		close(f.running)
		<-f.release
		if _, err := f.replay.Exec(ctx, id, sandbox.ExecRequest{Argv: []string{"./ripple-eval", "run"}}, io.Discard, io.Discard); err != nil {
			return nil, err
		}
		return answer(exit)
	case r.Method == "DELETE":
		f.destroys.Add(1)
		return answer("{}")
	case path != "":
		body, err := f.replay.Get(ctx, id, path)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: body}, nil
	}
	return answer(`{"id":"` + id + `","status":"running"}`)
}

// Withdrawing the sandbox after one run must not disturb another in progress.
func TestLostSandboxLeavesOtherRunsAlone(t *testing.T) {
	old := recoveryRetry
	recoveryRetry = 20 * time.Millisecond
	t.Cleanup(func() { recoveryRetry = old })
	net := &secondLost{running: make(chan struct{}), release: make(chan struct{})}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: net}}})
	if err != nil {
		t.Fatal(err)
	}
	// Runs before the workspace closes, which waits for the run.
	release := sync.OnceFunc(func() { close(net.release) })
	t.Cleanup(release)
	waitGap(t, a, "offered")
	amend(t, a)
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	var first struct {
		ID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "first", "", 202)), &first); err != nil {
		t.Fatal(err)
	}
	<-net.running
	request(t, s, "alice", "POST", "/api/runs", "second", "", 202)
	waitGap(t, a, "could not be confirmed")
	time.Sleep(10 * recoveryRetry)
	if net.destroys.Load() != 0 {
		t.Error("destroyed a sandbox in use")
	}
	release()
	a.Close()
	if body := request(t, s, "alice", "GET", "/api/runs/"+first.ID+"/snapshot", "", "", 200); !strings.Contains(body, `"status":"done"`) {
		t.Fatal(body)
	}
	if net.creates.Load() != 2 || net.destroys.Load() != 1 {
		t.Fatal(net.creates.Load(), net.destroys.Load())
	}
}
