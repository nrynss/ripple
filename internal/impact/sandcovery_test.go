package impact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/evalrun"
)

// cloud is an offline Sandcovery. It counts what a provider would bill for.
type cloud struct {
	mu                    sync.Mutex
	fault                 string
	cancel                context.CancelFunc
	records               []SandboxRecord
	files                 map[string][]byte
	creates, execs, drops int
	lists                 int
	pageSize              int
	listStatus            int
	listBody              string
}

func reply(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}

func encode(v any) string { b, _ := json.Marshal(v); return string(b) }

func (c *cloud) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/sandboxes")
	switch {
	case r.Method == "POST" && path == "":
		return c.create(r)
	case r.Method == "GET" && path == "":
		return c.page(r)
	case r.Method == "PUT":
		c.files[r.URL.Query().Get("path")], _ = io.ReadAll(r.Body)
		return reply(200, "{}"), nil
	case strings.HasSuffix(path, "/exec/stream"):
		return c.exec(r)
	case strings.HasSuffix(path, "/files/content"):
		return reply(200, string(c.files[r.URL.Query().Get("path")])), nil
	}
	for i := range c.records {
		if path != "/"+c.records[i].ID {
			continue
		}
		if r.Method == "DELETE" {
			c.drops++
			if c.fault == "destroy" {
				return reply(502, "{}"), nil
			}
			c.end(i, "destroyed")
		}
		return reply(200, encode(c.records[i])), nil
	}
	return reply(404, "{}"), nil
}

func (c *cloud) end(i int, reason string) {
	now := time.Now()
	c.records[i].Status, c.records[i].EndReason, c.records[i].EndedAt = "destroyed", reason, &now
}

func (c *cloud) create(r *http.Request) (*http.Response, error) {
	c.creates++
	c.files = map[string][]byte{}
	record := SandboxRecord{ID: fmt.Sprintf("sbx_%d", c.creates), Status: "running", CreatedAt: time.Now()}
	c.records = append([]SandboxRecord{record}, c.records...)
	switch c.fault {
	case "create reply lost":
		return nil, io.ErrUnexpectedEOF
	case "create cancelled":
		c.cancel()
		return nil, r.Context().Err()
	case "create unavailable":
		return reply(503, "{}"), nil
	case "create garbled":
		return reply(201, `{"id":`), nil
	}
	return reply(201, encode(record)), nil
}

func (c *cloud) exec(r *http.Request) (*http.Response, error) {
	var body struct {
		Command string `json:"command"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		return nil, err
	}
	const exit = "data: {\"type\":\"exit\",\"exit_code\":0}\n\n"
	if body.Command != "'./ripple-eval' 'run'" {
		return reply(200, exit), nil
	}
	c.execs++
	report, err := evalrun.Run(evalrun.Inputs{evalrun.OldPolicyFile: c.files[evalrun.OldPolicyFile], evalrun.NewPolicyFile: c.files[evalrun.NewPolicyFile],
		evalrun.TestsFile: c.files[evalrun.TestsFile], evalrun.CasesFile: c.files[evalrun.CasesFile]})
	if err != nil {
		return nil, err
	}
	c.files[evalrun.ResultsFile] = []byte(encode(report))
	switch c.fault {
	case "exec reply lost":
		return nil, io.ErrUnexpectedEOF
	case "exec stream cut":
		return reply(200, "data: {\"type\":\"stdout\",\"data\":\"x\"}\n\n"), nil
	case "exec cancelled":
		c.cancel()
		return nil, r.Context().Err()
	}
	return reply(200, exit), nil
}

func (c *cloud) page(r *http.Request) (*http.Response, error) {
	c.lists++
	if c.listStatus != 0 {
		return reply(c.listStatus, "{}"), nil
	}
	if c.listBody != "" {
		return reply(200, c.listBody), nil
	}
	records := slices.Clone(c.records)
	if r.URL.Query().Get("order") != "desc" {
		slices.Reverse(records)
	}
	size, start := len(records), 0
	if c.pageSize != 0 {
		size = c.pageSize
	}
	fmt.Sscan(r.URL.Query().Get("cursor"), &start)
	end := min(start+size, len(records))
	var next any
	if end < len(records) {
		next = fmt.Sprint(end)
	}
	return reply(200, encode(map[string]any{"data": append([]SandboxRecord{}, records[start:end]...), "next_cursor": next})), nil
}

func cloudRunner(t *testing.T, c *cloud) *Runner {
	t.Helper()
	r, err := NewSandcovery(operations(t), sandcovery.Config{APIKey: "offline-key", HTTPClient: &http.Client{Transport: c}})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func age(t *testing.T, r *Runner, id string, by time.Duration) {
	t.Helper()
	if _, err := r.DB.Writer().Exec("UPDATE runs SET finished_at=? WHERE id=?", stamp(time.Now().Add(-by)), id); err != nil {
		t.Fatal(err)
	}
}

func cleanup(t *testing.T, r *Runner, id string) (status, state string) {
	t.Helper()
	if err := r.DB.Reader().QueryRow("SELECT status,cleanup_status FROM runs WHERE id=?", id).Scan(&status, &state); err != nil {
		t.Fatal(err)
	}
	return
}

// Every fault happens after the provider acted, so a retry would pay twice.
func TestAmbiguousRepliesNeverRepeat(t *testing.T) {
	for _, tc := range []struct {
		fault, cleanup string
		execs, drops   int
	}{
		{"create reply lost", "unknown", 0, 0},
		{"create cancelled", "unknown", 0, 0},
		{"create unavailable", "unknown", 0, 0},
		{"create garbled", "unknown", 0, 0},
		{"exec reply lost", "destroyed", 1, 1},
		{"exec stream cut", "destroyed", 1, 1},
		{"exec cancelled", "destroyed", 1, 1},
		{"destroy", "pending", 1, 1},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			c := &cloud{fault: tc.fault, cancel: cancel}
			r := cloudRunner(t, c)
			w := testWorkload(t, []byte("trusted fake"))
			if _, err := r.Run(ctx, w, nil); err == nil {
				t.Fatal("fault went unreported")
			}
			if _, state := cleanup(t, r, "run"); state != tc.cleanup {
				t.Fatal(state)
			}
			if _, err := r.Run(t.Context(), w, nil); !errors.Is(err, ErrRunExists) {
				t.Fatal("same run was not refused", err)
			}
			c.fault = ""
			w.ID = "next"
			blocked := tc.cleanup != "destroyed"
			if open, err := r.Unresolved(t.Context()); err != nil || open != blocked {
				t.Fatal(open, err)
			}
			_, err := r.Run(t.Context(), w, nil)
			if errors.Is(err, ErrUnresolved) != blocked || (!blocked && err != nil) {
				t.Fatal(err)
			}
			want := 1
			if !blocked {
				want, tc.execs, tc.drops = 2, tc.execs+1, tc.drops+1
			}
			if c.creates != want || c.execs != tc.execs || c.drops != tc.drops {
				t.Fatalf("creates %d, executions %d, destroys %d", c.creates, c.execs, c.drops)
			}
		})
	}
}

func TestLostCreateNeedsProviderEvidence(t *testing.T) {
	c := &cloud{fault: "create reply lost", pageSize: 1}
	r := cloudRunner(t, c)
	w := testWorkload(t, []byte("trusted fake"))
	if _, err := r.Run(t.Context(), w, nil); !errors.Is(err, sandcovery.ErrOutcomeUnknown) {
		t.Fatal(err)
	}
	c.fault = ""
	blocked := func(why string) {
		t.Helper()
		if err := r.Reconcile(t.Context()); err == nil {
			t.Fatal("resolved", why)
		}
		if _, state := cleanup(t, r, "run"); state != "unknown" {
			t.Fatal(why, state)
		}
	}
	// A list taken too early could miss a request still on its way.
	c.end(0, "destroyed")
	blocked("within the sandbox lifetime")
	if c.lists != 0 {
		t.Fatal("asked the provider too early")
	}
	age(t, r, "run", sandboxTTL+settleGrace)
	// The provider made it before the run ended.
	c.records[0].CreatedAt = time.Now().Add(-sandboxTTL - 2*settleGrace)
	for _, status := range []string{"creating", "running", "paused", "destroying", "a new status"} {
		c.records[0].Status = status
		blocked("while " + status)
	}
	// A second page matters as much as the first.
	c.records = append([]SandboxRecord{{ID: "sbx_other", Status: "destroyed", CreatedAt: time.Now()}}, c.records...)
	blocked("with a live sandbox on the second page")
	c.end(1, "expired")
	c.listStatus = 503
	blocked("without an answer")
	c.listStatus = 0
	for _, body := range []string{"{}", "null", `{"data":[{}]}`, `{"data":[{"id":"x","created_at":"2026-12-12T00:00:00Z"}]}`, `{"data":[`} {
		c.listBody = body
		blocked("from " + body)
	}
	c.listBody = ""
	if err := r.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, state := cleanup(t, r, "run"); status != "unknown" || state != "expired" {
		t.Fatal(status, state)
	}
	if c.creates != 1 || c.execs != 0 || c.drops != 0 {
		t.Fatal("reconciling changed something at the provider")
	}
	w.ID = "next"
	if _, err := r.Run(t.Context(), w, nil); err != nil {
		t.Fatal(err)
	}
}

// A live sandbox more than a day older than the run cannot be its own.
func TestListStopsAtOlderSandboxes(t *testing.T) {
	c := &cloud{pageSize: 1, records: []SandboxRecord{
		{ID: "sbx_new", Status: "destroyed", CreatedAt: time.Now()},
		{ID: "sbx_old", Status: "running", CreatedAt: time.Now().Add(-25 * time.Hour)},
		{ID: "sbx_older", Status: "running", CreatedAt: time.Now().Add(-26 * time.Hour)},
	}}
	p := cloudRunner(t, c).Provider.(*Sandcovery)
	if err := p.Settled(t.Context(), time.Now().Add(-5*time.Minute)); err != nil || c.lists != 2 {
		t.Fatal(c.lists, err)
	}
	c.listBody = `{"data":[],"next_cursor":"again"}`
	if _, err := p.Sandboxes(t.Context(), time.Time{}); err == nil {
		t.Fatal("accepted an endless list")
	}
}

// A store that refuses the ending must not make an ended run look active.
func TestUnsavedEndingBlocks(t *testing.T) {
	for _, tc := range []struct{ fault, saved string }{
		{"create reply lost", "unknown"}, {"destroy", "pending"}, {"", "destroyed"},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			c := &cloud{fault: tc.fault}
			r := cloudRunner(t, c)
			w := testWorkload(t, []byte("trusted fake"))
			const refuse = `CREATE TRIGGER refuse BEFORE UPDATE OF finished_at ON runs BEGIN SELECT RAISE(ABORT,'refused'); END`
			if _, err := r.DB.Writer().Exec(refuse); err != nil {
				t.Fatal(err)
			}
			if _, err := r.Run(t.Context(), w, nil); err == nil {
				t.Fatal("unsaved ending went unreported")
			}
			c.fault = ""
			// Another Runner over the same store must see it too.
			other := &Runner{DB: r.DB, Provider: r.Provider}
			w.ID = "next"
			if _, err := other.Run(t.Context(), w, nil); !errors.Is(err, ErrUnresolved) || c.creates != 1 {
				t.Fatal("started beside an unsaved run", c.creates, err)
			}
			if open, err := other.Unresolved(t.Context()); err != nil || !open {
				t.Fatal(open, err)
			}
			if err := other.Reconcile(t.Context()); err == nil {
				t.Fatal("resolved without a saved ending")
			}
			if _, err := r.DB.Writer().Exec("DROP TRIGGER refuse"); err != nil {
				t.Fatal(err)
			}
			err := other.Reconcile(t.Context())
			if _, state := cleanup(t, r, "run"); (tc.saved == "unknown") != (err != nil) || (err != nil && state != "unknown") || (err == nil && state != "destroyed") {
				t.Fatal(state, err)
			}
			if len(r.unsaved()) != 0 {
				t.Fatal("kept a saved ending")
			}
			_, err = other.Run(t.Context(), w, nil)
			if errors.Is(err, ErrUnresolved) != (tc.saved == "unknown") {
				t.Fatal(err)
			}
		})
	}
}

// A possibly live sandbox blocks before its ending is written, so a run already
// waiting for the writer cannot slip in ahead of a slow save.
func TestEndingBlocksBeforeItIsSaved(t *testing.T) {
	r := cloudRunner(t, &cloud{})
	w := testWorkload(t, []byte("trusted fake"))
	_, report, err := w.prepare()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.reserve(t.Context(), w, report); err != nil {
		t.Fatal(err)
	}
	tx, err := r.DB.BeginWrite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	end := ending{status: "unknown", cleanup: "unknown", finished: stamp(time.Now())}
	saved := make(chan error, 1)
	go func() { saved <- r.finish(t.Context(), w.ID, end) }()
	for len(r.unsaved()) == 0 {
		select {
		case err := <-saved:
			t.Fatal("finished while another writer was active", err)
		case <-time.After(time.Millisecond):
		}
	}
	// The save cannot have failed yet, so this came before it.
	if len(saved) != 0 {
		t.Fatal("blocked only after the save failed")
	}
	if open, err := r.Unresolved(t.Context()); err != nil || !open {
		t.Fatal(open, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-saved; err != nil || len(r.unsaved()) != 0 {
		t.Fatal(err)
	}
	// A copy left behind after the row was closed must not block forever.
	r.hold(w.ID, end)
	age(t, r, w.ID, sandboxTTL+settleGrace)
	if err := r.Reconcile(t.Context()); err != nil || len(r.unsaved()) != 0 {
		t.Fatal("stale ending still blocks", err)
	}
}

func TestReconcileLeavesActiveRunsAlone(t *testing.T) {
	c := &cloud{}
	r := cloudRunner(t, c)
	w := testWorkload(t, []byte("trusted fake"))
	_, report, err := w.prepare()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.reserve(t.Context(), w, report); err != nil {
		t.Fatal(err)
	}
	if err := r.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if status, _ := cleanup(t, r, "run"); status != "allocating" {
		t.Fatal("closed an active run", status)
	}
	// A run that could not save its ending stops counting as active.
	if _, err := r.DB.Writer().Exec("UPDATE runs SET started_at=?", stamp(time.Now().Add(-2*runLimit))); err != nil {
		t.Fatal(err)
	}
	w.ID = "next"
	if _, err := r.Run(t.Context(), w, nil); !errors.Is(err, ErrUnresolved) {
		t.Fatal(err)
	}
	if err := r.Reconcile(t.Context()); err == nil {
		t.Fatal("resolved an abandoned run at once")
	}
	if status, state := cleanup(t, r, "run"); status != "unknown" || state != "unknown" {
		t.Fatal(status, state)
	}
}

func TestRecoverKnownSandbox(t *testing.T) {
	c := &cloud{fault: "destroy"}
	r := cloudRunner(t, c)
	if _, err := r.Run(t.Context(), testWorkload(t, []byte("trusted fake")), nil); err == nil {
		t.Fatal("cleanup failure went unreported")
	}
	if err := r.Reconcile(t.Context()); err == nil {
		t.Fatal("resolved without a destroy")
	}
	c.fault = ""
	if err := r.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, state := cleanup(t, r, "run"); state != "destroyed" || c.records[0].Live() || c.creates != 1 || c.execs != 1 {
		t.Fatal(state)
	}
}

func TestListErrorsHideTheKey(t *testing.T) {
	c := &cloud{listStatus: 401}
	p := cloudRunner(t, c).Provider.(*Sandcovery)
	_, err := p.Sandboxes(t.Context(), time.Time{})
	if err == nil || strings.Contains(err.Error(), "offline-key") {
		t.Fatal(err)
	}
	if _, err := NewSandcoveryProvider(sandcovery.Config{}); err == nil {
		t.Fatal("accepted no key")
	}
	if got := p.list; got != sandcoveryURL+"/sandboxes" {
		t.Fatal(got)
	}
}
