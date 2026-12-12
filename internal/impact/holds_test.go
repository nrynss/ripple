package impact

import (
	"errors"
	"testing"

	"github.com/nrynss/ripple/internal/policy"
)

func TestApprovedImpact(t *testing.T) {
	ctx := t.Context()
	db := operations(t)
	w := testWorkload(t, []byte("binary"))
	r := Runner{DB: db, Provider: &ReplayProvider{}}
	x, err := r.Run(ctx, w, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Verify(ctx, w, x); err != nil {
		t.Fatal(err)
	}
	// Reproduce the published operations rows without depending on history
	// (which itself imports impact to verify the manifest).
	execute := func(q string) {
		t.Helper()
		if _, err := db.Writer().ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	execute(`CREATE TABLE active_policies(scheme TEXT,active_commit TEXT,approval_id TEXT);
 CREATE TABLE activation_intents(approval_id TEXT,prior_active TEXT);
 INSERT INTO approvals VALUES ('candidate','run','alice','2024-10-29','2024-10-29','scheduled','candidate');
 INSERT INTO activation_intents VALUES ('candidate','base');
 INSERT INTO active_policies VALUES ('pmjay','candidate','candidate');`)
	if err := Apply(ctx, db, "pmjay", w); !errors.Is(err, ErrInactive) {
		t.Fatalf("scheduled approval: %v", err)
	}
	execute("UPDATE approvals SET status='active'")
	execute(`INSERT INTO decisions(id,case_id,policy_commit,verdict,trace_json,decided_at) VALUES('prior-3','SYN-003','base','ineligible','{}','2024-01-01')`)
	moved := w
	moved.CandidateCommit = "stale"
	if err := Apply(ctx, db, "pmjay", moved); !errors.Is(err, ErrUnverified) {
		t.Fatalf("changed candidate: %v", err)
	}
	apply := func() {
		t.Helper()
		if err := Apply(ctx, db, "pmjay", w); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	apply()
	s, err := Summary(ctx, db, w.ID)
	if err != nil || len(s.Cases) != 200 || s.Counts[policy.NewlyEligible] != 50 || s.Counts[policy.Unchanged] != 149 || s.Counts[policy.Unclear] != 1 || s.Counts[policy.LosingEligibility] != 0 {
		t.Fatalf("summary: %v %v", s.Counts, err)
	}
	for _, row := range s.Cases {
		if row.Held != (row.Group != policy.Unchanged) {
			t.Fatalf("wrong hold: %+v", row)
		}
	}
	explain := func(id string) Explanation {
		t.Helper()
		e, err := Explain(ctx, db, w.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	senior := explain("SYN-003")
	if senior.PreviousID != "prior-3" || senior.PreviousVerdict != policy.Ineligible || senior.PreviousID == senior.DecisionID || senior.Old.Verdict != policy.Ineligible || senior.New.Verdict != policy.Eligible || len(senior.New.Matched) != 1 || senior.New.Matched[0] != "expansion" || senior.NewEvidence["expansion"].Passage == "" || senior.OldEvidence["baseline"].SourceSHA256 == "" || senior.HoldReason == "" {
		t.Fatalf("missing cited change: %+v", senior)
	}
	if e := explain("SYN-006"); e.Held || e.Old.Verdict != policy.Eligible || e.New.Verdict != policy.Eligible {
		t.Fatal("prior coverage with missing age")
	}
	ambiguous := explain("SYN-005")
	if ambiguous.New.Verdict != policy.Unknown || len(ambiguous.New.Missing) == 0 || !ambiguous.Held {
		t.Fatal("missing review")
	}
	outreach := func(e Explanation) error {
		t.Helper()
		tx, err := db.BeginWrite(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		return CheckOutreach(ctx, tx, w.ID, e.ID, e.DecisionID)
	}
	if !errors.Is(outreach(senior), ErrHeld) {
		t.Fatal("outreach before clearance")
	}
	if err := ClearHold(ctx, db, w.ID, senior.ID, "reviewer", "  "); !errors.Is(err, ErrClearance) {
		t.Fatal("blank clearance")
	}
	for _, id := range []string{senior.ID, ambiguous.ID} {
		if err := ClearHold(ctx, db, w.ID, id, "reviewer", "checked evidence"); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	if err := ClearHold(ctx, db, w.ID, senior.ID, "other", "overwrite"); !errors.Is(err, ErrClearance) {
		t.Fatal("duplicate clearance")
	}
	if e := explain(senior.ID); e.Held || e.ClearedBy != "reviewer" || e.ClearanceReason != "checked evidence" || e.PreviousID != senior.PreviousID || e.DecisionID != senior.DecisionID {
		t.Fatal("lost history")
	}
	var n int
	if err := db.Reader().QueryRow("SELECT count(*) FROM decisions").Scan(&n); err != nil || n != 400 {
		t.Fatalf("decisions: %d, %v", n, err)
	}
	if err := outreach(senior); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(outreach(ambiguous), ErrHeld) {
		t.Fatal("unknown can receive outreach")
	}
	stale := senior
	stale.DecisionID = senior.PreviousID
	if !errors.Is(outreach(stale), ErrHeld) {
		t.Fatal("stale decision")
	}
	execute("UPDATE active_policies SET active_commit='other'")
	if !errors.Is(outreach(senior), ErrHeld) {
		t.Fatal("old policy outreach")
	}
	if err := ClearHold(ctx, db, w.ID, "SYN-007", "reviewer", "checked"); !errors.Is(err, ErrClearance) {
		t.Fatal("stale clearance")
	}
}
