package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/store"
)

func TestCandidateMovedAfterPreview(t *testing.T) {
	dir := t.TempDir()
	w := open(t, dir, []byte("offline-fixture"))
	req := w.preview()
	c, err := w.h.Candidate(t.Context(), req.Branch)
	check(t, err)
	changed, err := policy.Parse(c.NewPolicy)
	check(t, err)
	changed.Expression.Children[1].Value = json.Number("71")
	check(t, policy.Validate(changed))
	raw, err := json.Marshal(changed)
	check(t, err)
	// Simulate a writer advancing the branch behind an already open tab.
	db, err := sql.Open("doltlite", filepath.Join(dir, "policy.doltlite"))
	check(t, err)
	defer db.Close()
	tx, err := db.BeginTx(t.Context(), nil)
	check(t, err)
	defer tx.Rollback()
	_, err = tx.Exec("SELECT dolt_checkout(?)", req.Branch)
	check(t, err)
	_, err = tx.Exec("UPDATE policies SET policy_json=? WHERE scheme=?", string(raw), c.Scheme)
	check(t, err)
	var moved string
	check(t, tx.QueryRow("SELECT dolt_commit('-A','-m','Change threshold')").Scan(&moved))
	_, err = tx.Exec("SELECT dolt_checkout('main')")
	check(t, err)
	check(t, tx.Commit())
	if moved == "" || moved == req.CandidateCommit {
		t.Fatal("did not change candidate")
	}
	w.request("/api/approve", "stale", req, 409)
	head, err := w.h.Head(t.Context())
	check(t, err)
	var approvals int
	check(t, w.db.Reader().QueryRow("SELECT count(*) FROM approvals").Scan(&approvals))
	if head != req.BaseCommit || approvals != 0 {
		t.Fatal("stale candidate authorized")
	}
}

// The first destroy fails so a subsequent process must inspect and reclaim
// the same resource without executing a second time.
type interrupted struct {
	impact.ReplayProvider
	cancel               context.CancelFunc
	executions, destroys int
}

func (p *interrupted) Exec(ctx context.Context, id string, req sandbox.ExecRequest, out, stderr io.Writer) (int, error) {
	p.executions++
	io.WriteString(out, "raw-output-canary "+password)
	io.WriteString(stderr, "SYN-003 date_of_birth "+token)
	p.cancel()
	return -1, ctx.Err()
}
func (p *interrupted) Destroy(ctx context.Context, id string) error {
	p.destroys++
	if p.destroys == 1 {
		return errors.New("cleanup unavailable")
	}
	return p.ReplayProvider.Destroy(ctx, id)
}

func TestInterruptedSandbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := &interrupted{cancel: cancel}
	w := impact.Workload{ID: "fixture", BaseCommit: "base", CandidateCommit: "draft", Evaluator: []byte("linked-evaluator"), Inputs: evalrun.Inputs{}}
	w.SHA256 = map[string]string{impact.EvaluatorFile: digest(w.Evaluator)}
	for name, path := range map[string]string{
		evalrun.SchemeFile:    "schemes/pmjay/scheme.json",
		evalrun.OldPolicyFile: "testdata/rules/old-policy.json", evalrun.NewPolicyFile: "testdata/rules/new-policy.json",
		evalrun.CasesFile: "testdata/cases/cases.json", evalrun.TestsFile: "internal/evalrun/testdata/tests.json",
	} {
		b, err := ripple.Replay.ReadFile(path)
		check(t, err)
		w.Inputs[name] = b
		w.SHA256[name] = digest(b)
	}
	var id string
	if !t.Run("cancel", func(t *testing.T) {
		db, err := store.Open(t.Context(), path)
		check(t, err)
		defer db.Close()
		runner := impact.Runner{DB: db, Provider: p}
		var stages []string
		result, err := runner.Run(ctx, w, func(s string) { stages = append(stages, s) })
		id = result.SandboxID
		if err == nil || id == "" || result.Status != "unknown" || result.CleanupErr == nil || !slices.Equal(stages, []string{"staging", "running"}) {
			t.Fatal("interruption or output filtering failed")
		}
		if exists, err := p.Inspect(t.Context(), id); !exists || err != nil {
			t.Fatal("expected a pending resource")
		}
	}) {
		return
	}
	db, err := store.Open(t.Context(), path)
	check(t, err)
	defer db.Close()
	runner := impact.Runner{DB: db, Provider: p}
	check(t, runner.Recover(t.Context()))
	check(t, runner.Recover(t.Context()))
	if _, err := runner.Run(t.Context(), w, nil); !errors.Is(err, impact.ErrRunExists) {
		t.Fatal("retried interrupted run")
	}
	if _, err := p.Inspect(t.Context(), id); !errors.Is(err, sandbox.ErrNotFound) || p.executions != 1 || p.destroys != 2 {
		t.Fatal("resource leaked or operations duplicated")
	}
	var status, cleanup, mode string
	check(t, db.Reader().QueryRow("SELECT status,cleanup_status,mode FROM runs JOIN run_manifests ON runs.id=run_manifests.run_id WHERE runs.id=?", w.ID).Scan(&status, &cleanup, &mode))
	if status != "unknown" || cleanup != "destroyed" || mode != "fixture" {
		t.Fatal("incorrect recovery status")
	}
}
