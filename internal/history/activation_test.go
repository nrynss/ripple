package history

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/store"
)

type approvalFixture struct {
	*Activator
	req      ApprovalRequest
	reviewer Reviewer
	pins     Pins
	today    time.Time
	dir      string
}

func (f *approvalFixture) open(t *testing.T) {
	t.Helper()
	var err error
	f.History, err = Open(t.Context(), filepath.Join(f.dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, tests := historyFixture(t)
	f.History.Trust("pmjay", documents.Digest(tests))
	f.History.Trust("other", documents.Digest(tests))
	f.DB, err = store.Open(t.Context(), filepath.Join(f.dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	h, db := f.History, f.DB
	t.Cleanup(func() { h.Close(); db.Close() })
}

func manifest(t *testing.T, id string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../schemes/pmjay/scheme.json")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Replace(b, []byte(`"id": "pmjay"`), []byte(`"id": "`+id+`"`), 1)
}

func prepareFixture(t *testing.T) *approvalFixture {
	t.Helper()
	ctx := t.Context()
	f := &approvalFixture{Activator: &Activator{}, dir: t.TempDir(), today: time.Date(2024, 10, 29, 12, 0, 0, 0, time.UTC), reviewer: Reviewer{ID: "alice", Authenticated: true, Human: true}}
	f.open(t)
	old, next, tests := historyFixture(t)
	base, err := f.History.Seed(ctx, "pmjay", old)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.History.Propose(ctx, "pmjay", base, next.Evidence["expansion"].SourceSHA256, next, tests)
	if err != nil {
		t.Fatal(err)
	}
	f.preview(t, "run-one", c)
	return f
}

func (f *approvalFixture) preview(t *testing.T, runID string, c Candidate) {
	t.Helper()
	ctx := t.Context()
	f.req = ApprovalRequest{runID, c.Branch, c.BaseCommit, c.CandidateCommit}
	read := func(name string) []byte {
		b, err := os.ReadFile("../../testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	inputs := evalrun.Inputs{evalrun.SchemeFile: manifest(t, c.Scheme), evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: read("cases/cases.json")}
	binary := []byte("replay binary")
	digests := map[string]string{impact.EvaluatorFile: documents.Digest(binary)}
	for name, data := range inputs {
		digests[name] = documents.Digest(data)
	}
	run := impact.Workload{ID: f.req.RunID, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit, Evaluator: binary, Inputs: inputs, SHA256: digests}
	runner := impact.Runner{DB: f.DB, Provider: &impact.ReplayProvider{}}
	x, err := runner.Run(ctx, run, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Verify(ctx, run, x); err != nil {
		t.Fatal(err)
	}
	f.pins = Pins{digests[impact.EvaluatorFile], digests[evalrun.CasesFile], "2024-10-29", "replay", digests[evalrun.SchemeFile]}
	f.Inputs = func(context.Context) (Pins, error) { return f.pins, nil }
	f.Now = func() time.Time { return f.today }
	archive := documents.Archive(filepath.Join(f.dir, "documents"))
	for _, name := range []string{"policy/evidence.json", "policy/pib-2069177.txt"} {
		if _, err := archive.Put(read(name)); err != nil {
			t.Fatal(err)
		}
	}
	f.VerifyEvidence = func(ctx context.Context, e policy.Evidence) error {
		data, err := archive.Read(e.SourceSHA256)
		if err != nil || !bytes.Contains(data, []byte(e.Passage)) {
			return errors.New("missing passage")
		}
		return nil
	}
}

func (f *approvalFixture) assertActive(t *testing.T, want string) {
	t.Helper()
	hash, err := f.Active(t.Context(), "pmjay")
	if err != nil || hash != want {
		t.Fatalf("active=%s, want %s, err %v", hash, want, err)
	}
}

func TestActivationCrashRecovery(t *testing.T) {
	for _, phase := range []string{"intent", "merge", "activation"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			f := prepareFixture(t)
			if err := f.prepare(ctx, f.reviewer, f.req); err != nil {
				t.Fatal(err)
			}
			if phase != "intent" {
				if err := f.merge(ctx, f.req.CandidateCommit); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "activation" {
				if _, err := f.resume(ctx, f.req.CandidateCommit); err != nil {
					t.Fatal(err)
				}
				f.assertActive(t, f.req.CandidateCommit)
			} else {
				f.assertActive(t, f.req.BaseCommit)
			}
			if err := f.DB.Close(); err != nil {
				t.Fatal(err)
			}
			if err := f.History.Close(); err != nil {
				t.Fatal(err)
			}
			f.open(t)
			for range 2 {
				if err := f.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
			}
			f.assertActive(t, f.req.CandidateCommit)
			result, err := f.Approve(ctx, f.reviewer, f.req)
			if err != nil || result.Status != "active" || result.MergedCommit != f.req.CandidateCommit || result.Reviewer != "alice" {
				t.Fatalf("retry: %+v %v", result, err)
			}
			var n int
			if err := f.DB.Reader().QueryRow("SELECT count(*) FROM approvals").Scan(&n); err != nil || n != 1 {
				t.Fatal("duplicate approvals")
			}
		})
	}
}

func TestFutureActivation(t *testing.T) {
	ctx := t.Context()
	f := prepareFixture(t)
	f.today = f.today.AddDate(0, 0, -1)
	result, err := f.Approve(ctx, f.reviewer, f.req)
	if err != nil || result.Status != "scheduled" {
		t.Fatalf("schedule: %+v %v", result, err)
	}
	if err := f.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	f.assertActive(t, f.req.BaseCommit)
	if head, err := f.History.Head(ctx); err != nil || head != f.req.CandidateCommit {
		t.Fatal("future approval was not merged")
	}
	f.today = f.today.AddDate(0, 0, 1)
	valid := f.pins
	f.pins.DatasetSHA256 = "drift"
	if err := f.Reconcile(ctx); !errors.Is(err, ErrPreview) {
		t.Fatalf("changed inputs: %v", err)
	}
	f.assertActive(t, f.req.BaseCommit)
	f.pins = valid
	old, _, _ := historyFixture(t)
	if _, err := f.History.Seed(ctx, "other", old); err != nil {
		t.Fatal(err)
	}
	if err := f.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	f.assertActive(t, f.req.CandidateCommit)
}

func TestRejectStaleOrUnauthenticatedApproval(t *testing.T) {
	ctx := t.Context()
	f := prepareFixture(t)
	for _, r := range []Reviewer{{"alice", true, false}, {"alice", false, true}, {"", true, true}} {
		if _, err := f.Approve(ctx, r, f.req); !errors.Is(err, ErrReviewer) {
			t.Fatal(err)
		}
	}
	valid := f.pins
	for _, field := range []*string{&f.pins.SchemeSHA256, &f.pins.EvaluatorSHA256, &f.pins.DatasetSHA256, &f.pins.Mode, &f.pins.EvaluationDate} {
		*field = "drift"
		if _, err := f.Approve(ctx, f.reviewer, f.req); !errors.Is(err, ErrPreview) {
			t.Fatal(err)
		}
		f.pins = valid
	}
	original := f.VerifyEvidence
	f.VerifyEvidence = func(context.Context, policy.Evidence) error { return errors.New("source missing") }
	if _, err := f.Approve(ctx, f.reviewer, f.req); err == nil {
		t.Fatal("missing source accepted")
	}
	f.VerifyEvidence = original
	if _, err := f.DB.Writer().Exec("UPDATE runs SET status='failed'"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Approve(ctx, f.reviewer, f.req); !errors.Is(err, impact.ErrUnverified) {
		t.Fatal(err)
	}
	if head, err := f.History.Head(ctx); err != nil || head != f.req.BaseCommit {
		t.Fatal("rejection moved main")
	}
	old, _, _ := historyFixture(t)
	if _, err := f.History.Seed(ctx, "other", old); err != nil {
		t.Fatal(err)
	}
	// Seeding another scheme advances main without touching this scheme's
	// row, so it no longer stales the base; the failed run still refuses.
	if _, err := f.Approve(ctx, f.reviewer, f.req); !errors.Is(err, impact.ErrUnverified) {
		t.Fatal(err)
	}
	var n int
	if err := f.DB.Reader().QueryRow("SELECT count(*) FROM approvals").Scan(&n); err != nil || n != 0 {
		t.Fatal("rejected request wrote an approval")
	}
}

func TestRecoverIntentAfterUnrelatedCommit(t *testing.T) {
	for _, phase := range []string{"before-merge", "after-merge"} {
		t.Run(phase, func(t *testing.T) {
			ctx := t.Context()
			f := prepareFixture(t)
			if err := f.prepare(ctx, f.reviewer, f.req); err != nil {
				t.Fatal(err)
			}
			if phase == "after-merge" {
				if err := f.merge(ctx, f.req.CandidateCommit); err != nil {
					t.Fatal(err)
				}
			}
			old, next, tests := historyFixture(t)
			base, err := f.History.Seed(ctx, "other", old)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := f.Reconcile(ctx); err != nil {
					t.Fatal(err)
				}
			}
			// An unrelated seed advances main without changing this scheme's
			// row, so recovery merges and activates in both phases.
			f.assertActive(t, f.req.CandidateCommit)
			if _, err := f.Approve(ctx, f.reviewer, f.req); err != nil {
				t.Fatalf("retry approval after unrelated commit: %v", err)
			}
			c, err := f.History.Propose(ctx, "other", base, next.Evidence["expansion"].SourceSHA256, next, tests)
			if err != nil {
				t.Fatal(err)
			}
			f.preview(t, "run-other", c)
			if approval, err := f.Approve(ctx, f.reviewer, f.req); err != nil || approval.Status != "active" {
				t.Fatalf("unrelated approval blocked: %+v %v", approval, err)
			}
		})
	}
}
