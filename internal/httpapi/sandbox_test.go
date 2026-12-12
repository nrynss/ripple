package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/history"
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
	read := func(name string) []byte {
		data, err := ripple.Replay.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	a.cases = read("testdata/cases/cases.json")
	a.candidate = history.Candidate{BaseCommit: "base", CandidateCommit: "candidate", OldPolicy: read("testdata/rules/old-policy.json"),
		NewPolicy: read("testdata/rules/new-policy.json"), Tests: read("internal/evalrun/testdata/tests.json")}
	s := httptest.NewServer(a.Handler())
	defer s.Close()

	request(t, s, "alice", "POST", "/api/runs", "first", "", 202)
	waitGap(t, a, "could not be confirmed")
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
