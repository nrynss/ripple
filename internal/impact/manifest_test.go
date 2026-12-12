package impact

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/store"
)

func TestVerifiedManifestReopens(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	r := Runner{DB: db, Provider: &ReplayProvider{}}
	w := testWorkload(t, []byte("binary"))
	x, err := r.Run(ctx, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(ctx, db, w.ID); !errors.Is(err, ErrUnverified) {
		t.Fatal("collected report was trusted")
	}
	moved := w
	moved.CandidateCommit = "other"
	if _, err := r.Verify(ctx, moved, x); !errors.Is(err, ErrUnverified) {
		t.Fatal("changed candidate accepted")
	}
	moved = w
	moved.Evaluator = []byte("other")
	if _, err := r.Verify(ctx, moved, x); !errors.Is(err, ErrUnverified) {
		t.Fatal("changed evaluator accepted")
	}
	m, err := r.Verify(ctx, w, x)
	if err != nil {
		t.Fatal(err)
	}
	if m.OutputSHA256 != digest(x.Artifact) || m.Mode != "replay" || m.CandidateCommit != w.CandidateCommit || m.Report.Comparison.Counts[policy.NewlyEligible] != 50 {
		t.Fatal("invalid verified manifest")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	loaded, err := LoadManifest(ctx, db, w.ID)
	if err != nil || loaded.binding() != m.binding() {
		t.Fatalf("reopen: %v", err)
	}
	for _, alter := range []string{"UPDATE runs SET evaluator_sha256='other'", "UPDATE runs SET cleanup_status='pending'", "UPDATE runs SET output_sha256='other'", "UPDATE run_manifests SET report_json='{}'", "UPDATE run_manifests SET mode='live'"} {
		if _, err := db.Writer().Exec(alter); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadManifest(ctx, db, w.ID); !errors.Is(err, ErrUnverified) {
			t.Fatalf("accepted %s", alter)
		}
		if _, err := db.Writer().Exec("UPDATE runs SET evaluator_sha256=?,cleanup_status='destroyed',output_sha256=?", m.EvaluatorSHA256, m.OutputSHA256); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Writer().Exec("UPDATE run_manifests SET mode='replay',report_json=?", x.Artifact); err != nil {
			t.Fatal(err)
		}
	}
}

type alteredProvider struct {
	ReplayProvider
	mutate func(*evalrun.Report)
}

func (p *alteredProvider) Get(ctx context.Context, id, path string) (io.ReadCloser, error) {
	file, err := p.ReplayProvider.Get(ctx, id, path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var report evalrun.Report
	if err := json.NewDecoder(file).Decode(&report); err != nil {
		return nil, err
	}
	p.mutate(&report)
	data, err := json.Marshal(report)
	return io.NopCloser(bytes.NewReader(data)), err
}

func TestRejectUntrustedResult(t *testing.T) {
	for name, mutate := range map[string]func(*evalrun.Report){
		"duplicate":  func(r *evalrun.Report) { r.Comparison.Changes[1].ID = r.Comparison.Changes[0].ID },
		"missing":    func(r *evalrun.Report) { r.Comparison.Changes = r.Comparison.Changes[1:] },
		"digest":     func(r *evalrun.Report) { r.InputSHA256[evalrun.TestsFile] = "other" },
		"clause":     func(r *evalrun.Report) { r.Comparison.Changes[0].New.Trace[0].ClauseID = "other" },
		"outcome":    func(r *evalrun.Report) { r.Comparison.Changes[0].New.Verdict = policy.Eligible },
		"tests":      func(r *evalrun.Report) { r.Tests = evalrun.Fail },
		"validation": func(r *evalrun.Report) { r.Validation = evalrun.Skipped },
	} {
		t.Run(name, func(t *testing.T) {
			ctx := t.Context()
			r := Runner{DB: operations(t), Provider: &alteredProvider{mutate: mutate}}
			w := testWorkload(t, []byte("binary"))
			x, err := r.Run(ctx, w, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Verify(ctx, w, x); !errors.Is(err, ErrUnverified) {
				t.Fatalf("accepted modified artifact: %v", err)
			}
			if _, err := LoadManifest(ctx, r.DB, w.ID); !errors.Is(err, ErrUnverified) {
				t.Fatal("unverified manifest available")
			}
		})
	}
}

func TestRecoveryDoesNotRepeatExecution(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	p := &probe{t: t, db: db, mode: "cleanup"}
	r := Runner{DB: db, Provider: p}
	w := testWorkload(t, []byte("binary"))
	x, err := r.Run(ctx, w, nil)
	if !errors.Is(err, io.ErrClosedPipe) || x.CleanupErr == nil {
		t.Fatal("failed to simulate cleanup failure")
	}
	if _, err := r.Verify(ctx, w, x); !errors.Is(err, ErrUnverified) {
		t.Fatal("verified before cleanup")
	}
	if _, err := db.Writer().Exec("UPDATE runs SET status='running',finished_at=NULL WHERE id='run'"); err != nil {
		t.Fatal(err)
	}
	w.ID = "lost"
	p.mode = "create"
	if _, err := r.Run(ctx, w, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("expected lost allocation")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r.DB = db
	p.db = db
	wrong := Runner{DB: db, Provider: &ReplayProvider{}}
	if err := wrong.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	p.mode = "cleanup"
	if err := r.Recover(ctx); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected pending cleanup: %v", err)
	}
	p.mode = ""
	for range 2 {
		if err := r.Recover(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for id, cleanup := range map[string]string{"run": "destroyed", "lost": "unknown"} {
		var got, status string
		if err := db.Reader().QueryRow("SELECT status,cleanup_status FROM runs WHERE id=?", id).Scan(&status, &got); err != nil || status != "unknown" || got != cleanup {
			t.Fatalf("recovery %s %s/%s: %v", id, status, got, err)
		}
	}
	if p.creates != 2 || p.execs != 1 || p.destroys != 3 {
		t.Fatalf("calls %d/%d/%d", p.creates, p.execs, p.destroys)
	}
}

// Runs recorded before reports named their scheme cannot prove which rules
// they were checked against, so a new preview is needed.
func TestRunWithoutSchemeIsRefused(t *testing.T) {
	ctx := t.Context()
	db := operations(t)
	r := Runner{DB: db, Provider: &ReplayProvider{}}
	w := testWorkload(t, []byte("binary"))
	x, err := r.Run(ctx, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := r.Verify(ctx, w, x)
	if err != nil {
		t.Fatal(err)
	}
	if m.Report.Scheme != "pmjay" || m.Report.InputSHA256[evalrun.SchemeFile] != w.SHA256[evalrun.SchemeFile] {
		t.Fatal("run is not bound to its scheme")
	}
	// Rewrite the record consistently, as the earlier release would have saved it.
	m.Report.Scheme, m.Report.SchemeVersion = "", ""
	delete(m.Report.InputSHA256, evalrun.SchemeFile)
	raw, err := json.Marshal(m.Report)
	if err != nil {
		t.Fatal(err)
	}
	m.OutputSHA256 = digest(raw)
	if _, err := db.Writer().Exec("UPDATE runs SET output_sha256=?", m.OutputSHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Writer().Exec("UPDATE run_manifests SET report_json=?,binding_sha256=?", raw, m.binding()); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadManifest(ctx, db, w.ID); !errors.Is(err, ErrUnverified) {
		t.Fatal("accepted a run without a scheme:", err)
	}
}
