package impact

import (
	"context"
	"encoding/json"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/policy"
)

// Scope run access before reading these private projections. Summary
// deliberately omits evidence, decision traces and clearance notes.
type CaseRow struct {
	ID         string       `json:"id"`
	DecisionID string       `json:"decision_id"`
	Group      policy.Group `json:"group"`
	Held       bool         `json:"held"`
}
type CaseSummary struct {
	Counts map[policy.Group]int `json:"counts"`
	Cases  []CaseRow            `json:"cases"`
}
type Explanation struct {
	PreviousVerdict policy.Verdict `json:"previous_verdict"`
	CaseRow
	PreviousID      string                     `json:"previous_id"`
	Old             policy.Result              `json:"old"`
	New             policy.Result              `json:"new"`
	OldEvidence     map[string]policy.Evidence `json:"old_evidence"`
	NewEvidence     map[string]policy.Evidence `json:"new_evidence"`
	HoldReason      string                     `json:"hold_reason,omitempty"`
	ClearedBy       string                     `json:"cleared_by,omitempty"`
	ClearanceReason string                     `json:"clearance_reason,omitempty"`
	ClearedAt       string                     `json:"cleared_at,omitempty"`
}

const rowFields = `d.case_id,d.id,i.group_name,i.hold_reason<>'' AND i.cleared_at IS NULL`

func Summary(ctx context.Context, db *sqlite.DB, runID string) (CaseSummary, error) {
	rows, err := db.Reader().QueryContext(ctx, `SELECT `+rowFields+` FROM decisions d JOIN case_impacts i ON i.decision_id=d.id WHERE d.run_id=? ORDER BY d.case_id`, runID)
	if err != nil {
		return CaseSummary{}, err
	}
	defer rows.Close()
	s := CaseSummary{Counts: map[policy.Group]int{policy.NewlyEligible: 0, policy.LosingEligibility: 0, policy.Unchanged: 0, policy.Unclear: 0}}
	for rows.Next() {
		var r CaseRow
		if err := rows.Scan(&r.ID, &r.DecisionID, &r.Group, &r.Held); err != nil {
			return CaseSummary{}, err
		}
		s.Cases = append(s.Cases, r)
		s.Counts[r.Group]++
	}
	if err := rows.Err(); err != nil {
		return CaseSummary{}, err
	}
	if len(s.Cases) == 0 {
		return CaseSummary{}, ErrInactive
	}
	return s, nil
}

func Explain(ctx context.Context, db *sqlite.DB, runID, caseID string) (Explanation, error) {
	var e Explanation
	var old, next, oldRefs, newRefs []byte
	err := db.Reader().QueryRowContext(ctx, `SELECT `+rowFields+`,d.previous_id,b.verdict,i.old_trace_json,d.trace_json,x.old_json,x.new_json,
 i.hold_reason,coalesce(i.cleared_by,''),coalesce(i.clearance_reason,''),coalesce(i.cleared_at,'')
 FROM decisions d JOIN decisions b ON d.previous_id=b.id AND d.case_id=b.case_id
 JOIN case_impacts i ON i.decision_id=d.id JOIN impact_evidence x ON d.run_id=x.run_id
 WHERE d.run_id=? AND d.case_id=?`, runID, caseID).Scan(&e.ID, &e.DecisionID, &e.Group, &e.Held, &e.PreviousID, &e.PreviousVerdict, &old, &next, &oldRefs, &newRefs, &e.HoldReason, &e.ClearedBy, &e.ClearanceReason, &e.ClearedAt)
	if err != nil {
		return Explanation{}, err
	}
	if json.Unmarshal(old, &e.Old) != nil || json.Unmarshal(next, &e.New) != nil || json.Unmarshal(oldRefs, &e.OldEvidence) != nil || json.Unmarshal(newRefs, &e.NewEvidence) != nil {
		return Explanation{}, ErrUnverified
	}
	return e, nil
}
