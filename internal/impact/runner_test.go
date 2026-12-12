package impact

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/store"
)

func testWorkload(t *testing.T, executable []byte) Workload {
	t.Helper()
	w := Workload{ID: "run", BaseCommit: "base", CandidateCommit: "candidate", Evaluator: executable, Inputs: evalrun.Inputs{}, SHA256: map[string]string{EvaluatorFile: fmt.Sprintf("%x", sha256.Sum256(executable))}}
	for _, name := range evalrun.InputNames() {
		dir := "../../testdata/rules"
		switch name {
		case evalrun.SchemeFile:
			dir = "../../schemes/pmjay"
		case evalrun.CasesFile:
			dir = "../../testdata/cases"
		case evalrun.TestsFile:
			dir = "../evalrun/testdata"
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		w.Inputs[name] = data
		w.SHA256[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	return w
}
func operations(t *testing.T) *sqlite.DB {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

type probe struct {
	ReplayProvider
	t                        *testing.T
	db                       *sqlite.DB
	mode                     string
	cancel                   context.CancelFunc
	creates, execs, destroys int
}

func (p *probe) Create(ctx context.Context, s sandbox.CreateSpec) (string, error) {
	p.creates++
	if s.TTL != 3*time.Minute {
		p.t.Error("unexpected TTL")
	}
	if p.mode == "create" {
		return "", io.ErrUnexpectedEOF
	}
	return p.ReplayProvider.Create(ctx, s)
}
func (p *probe) Put(ctx context.Context, id, path string, body io.Reader, executable bool) error {
	var saved string
	if err := p.db.Reader().QueryRowContext(ctx, "SELECT sandbox_id FROM runs WHERE id='run' AND status='running' AND cleanup_status='pending'").Scan(&saved); err != nil || saved != id {
		p.t.Errorf("ID not durable at stage: %v", err)
	}
	return p.ReplayProvider.Put(ctx, id, path, body, executable)
}
func (p *probe) Exec(ctx context.Context, id string, req sandbox.ExecRequest, stdout, stderr io.Writer) (int, error) {
	p.execs++
	io.WriteString(stdout, "private case data")
	io.WriteString(stderr, "private credential")
	switch p.mode {
	case "cancel":
		p.cancel()
		return 0, ctx.Err()
	case "exit", "both":
		return 2, nil
	case "lost":
		return 0, io.ErrUnexpectedEOF
	}
	return p.ReplayProvider.Exec(ctx, id, req, stdout, stderr)
}
func (p *probe) Destroy(ctx context.Context, id string) error {
	p.destroys++
	if ctx.Err() != nil {
		p.t.Error("cleanup used cancelled context")
	}
	if p.mode == "cleanup" || p.mode == "both" {
		return io.ErrClosedPipe
	}
	return p.ReplayProvider.Destroy(ctx, id)
}

func TestRunLifecycle(t *testing.T) {
	for _, tc := range []struct {
		mode, status, cleanup string
		execs, destroys, exit int
		want                  error
	}{
		{"success", "collected", "destroyed", 1, 1, 0, nil},
		{"create", "unknown", "unknown", 0, 0, -1, io.ErrUnexpectedEOF},
		{"lost", "unknown", "destroyed", 1, 1, -1, io.ErrUnexpectedEOF},
		{"cancel", "unknown", "destroyed", 1, 1, -1, context.Canceled},
		{"exit", "exited", "destroyed", 1, 1, 2, sandbox.ErrExited},
		{"cleanup", "collected", "pending", 1, 1, 0, io.ErrClosedPipe},
		{"both", "exited", "pending", 1, 1, 2, sandbox.ErrExited},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			db := operations(t)
			p := &probe{t: t, db: db, mode: tc.mode, cancel: cancel}
			r := Runner{DB: db, Provider: p}
			w := testWorkload(t, []byte("trusted fake"))
			var stages []string
			result, err := r.Run(ctx, w, func(s string) { stages = append(stages, s) })
			if !errors.Is(err, tc.want) || result.Status != tc.status || result.ExitCode != tc.exit || errors.Is(result.CleanupErr, io.ErrClosedPipe) != (tc.cleanup == "pending") {
				t.Fatalf("status %q, exit %d, cleanup %v, error %v", result.Status, result.ExitCode, result.CleanupErr, err)
			}
			var status, cleanup, digest string
			if err := db.Reader().QueryRow("SELECT status,cleanup_status,coalesce(output_sha256,'') FROM runs WHERE id='run' AND finished_at IS NOT NULL").Scan(&status, &cleanup, &digest); err != nil || status != tc.status || cleanup != tc.cleanup {
				t.Fatalf("saved %s/%s: %v", status, cleanup, err)
			}
			var want []string
			if tc.execs > 0 {
				want = []string{"staging", "running"}
			}
			if tc.status == "collected" {
				want = append(want, "collected")
				var report evalrun.Report
				if json.Unmarshal(result.Artifact, &report) != nil || report.Status != evalrun.Pass || report.Comparison == nil || len(report.Comparison.Changes) != 200 || digest != fmt.Sprintf("%x", sha256.Sum256(result.Artifact)) {
					t.Fatal("expected complete comparison and digest")
				}
			} else if len(result.Artifact) > 0 || digest != "" {
				t.Fatal("unexpected artifact")
			}
			if !slices.Equal(stages, want) {
				t.Errorf("unsafe stages %q", stages)
			}
			if _, err := r.Run(t.Context(), w, nil); !errors.Is(err, ErrRunExists) {
				t.Fatalf("duplicate: %v", err)
			}
			if p.creates != 1 || p.execs != tc.execs || p.destroys != tc.destroys {
				t.Fatalf("calls %d/%d/%d", p.creates, p.execs, p.destroys)
			}
		})
	}
}

func TestInvalidInputsNeverAllocate(t *testing.T) {
	p := &probe{t: t, db: operations(t)}
	r := Runner{DB: p.db, Provider: p}
	w := testWorkload(t, []byte("evaluator"))
	w.Inputs[evalrun.CasesFile] = []byte(`[{"synthetic":false,"id":"case","previously_eligible":true}]`)
	if _, err := r.Run(t.Context(), w, nil); err == nil {
		t.Fatal("accepted hash mismatch")
	}
	w.SHA256[evalrun.CasesFile] = fmt.Sprintf("%x", sha256.Sum256(w.Inputs[evalrun.CasesFile]))
	if _, err := r.Run(t.Context(), w, nil); err == nil {
		t.Fatal("accepted non-synthetic case")
	}
	if p.creates != 0 {
		t.Fatal("allocated for invalid input")
	}
}

// Optional, billable smoke. Set RIPPLE_LIVE_SANDCOVERY=1, SANDCOVERY_API_KEY,
// and RIPPLE_EVALUATOR pointing to a trusted Linux amd64 cgo-disabled build.
// Pin its release digest separately in RIPPLE_EVALUATOR_SHA256.
func TestLiveSandcovery(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_SANDCOVERY") != "1" {
		t.Skip("billable live smoke disabled")
	}
	binary, err := os.ReadFile(os.Getenv("RIPPLE_EVALUATOR"))
	if err != nil {
		t.Fatal("missing evaluator build")
	}
	w := testWorkload(t, binary)
	w.SHA256[EvaluatorFile] = os.Getenv("RIPPLE_EVALUATOR_SHA256")
	r, err := NewSandcovery(operations(t), sandcovery.Config{APIKey: os.Getenv("SANDCOVERY_API_KEY")})
	if err != nil {
		t.Fatal("invalid Sandcovery setup")
	}
	result, err := r.Run(t.Context(), w, nil)
	if err != nil || result.CleanupErr != nil {
		t.Fatalf("sandbox status %s, cleanup pending %t", result.Status, result.CleanupErr != nil)
	}
	var report evalrun.Report
	if json.Unmarshal(result.Artifact, &report) != nil || report.Status != evalrun.Pass || report.Comparison == nil || len(report.Comparison.Changes) != 200 {
		t.Fatal("unexpected live verdict")
	}
}
