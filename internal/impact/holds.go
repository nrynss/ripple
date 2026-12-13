package impact

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/policy"
)

var (
	ErrInactive  = errors.New("impact: approved run is not active")
	ErrHeld      = errors.New("impact: decision is not cleared for outreach")
	ErrClearance = errors.New("impact: open hold, reviewer and reason required")
)

// One immutable result per case and run. The clearance is the only
// mutable part. Evidence is stored once for the entire approved run.
const impactTables = `
CREATE TABLE IF NOT EXISTS impact_evidence (
 run_id TEXT PRIMARY KEY NOT NULL REFERENCES runs(id),
 old_json TEXT NOT NULL, new_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS case_impacts (
 decision_id TEXT PRIMARY KEY NOT NULL REFERENCES decisions(id),
 group_name TEXT NOT NULL, hold_reason TEXT NOT NULL, old_trace_json TEXT NOT NULL,
 cleared_by TEXT, clearance_reason TEXT, cleared_at TEXT
);`

const activeRun = ` FROM approvals a JOIN active_policies p
 ON p.approval_id=a.id AND p.active_commit=a.merged_commit
 JOIN runs r ON r.id=a.run_id AND r.candidate_commit=p.active_commit
 WHERE a.status='active' AND r.status='verified' AND a.run_id=?`

// Apply runs the comparison again on the host using the exact approved
// inputs. It is safe to resume from startup after publication or a crash.
func Apply(ctx context.Context, db *sqlite.DB, scheme string, w Workload) error {
	_, report, err := w.prepare()
	if err != nil {
		return err
	}
	if !passed(report) || report.Scheme != scheme {
		return ErrUnverified
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}

	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	m, err := LoadForDisplay(ctx, db, w.ID)
	if err != nil {
		return err
	}
	if m.BaseCommit != w.BaseCommit || m.CandidateCommit != w.CandidateCommit {
		return ErrUnverified
	}
	if m.Report.Scheme == "" {
		if !m.matchesLegacyReport(report) {
			return ErrUnverified
		}
	} else if m.OutputSHA256 != digest(raw) || m.EvaluatorSHA256 != w.SHA256[EvaluatorFile] {
		return ErrUnverified
	}
	var prior string
	err = tx.QueryRowContext(ctx, `SELECT (SELECT prior_active FROM activation_intents WHERE approval_id=a.id)`+activeRun+` AND p.scheme=?`, w.ID, scheme).Scan(&prior)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInactive
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, impactTables); err != nil {
		return err
	}
	citations := func(name string) (string, error) {
		p, err := policy.Parse(w.Inputs[name])
		if err != nil {
			return "", err
		}
		b, err := json.Marshal(p.Evidence)
		return string(b), err
	}
	old, err := citations(evalrun.OldPolicyFile)
	if err != nil {
		return err
	}
	next, err := citations(evalrun.NewPolicyFile)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO impact_evidence VALUES(?,?,?) ON CONFLICT(run_id) DO NOTHING`, w.ID, old, next)
	if err != nil {
		return err
	}
	// The evidence and every decision are committed atomically. A repeated
	// run must not re-open a hold a reviewer has already cleared.
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, change := range report.Comparison.Changes {
		if err := record(ctx, tx, m, prior, change, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func record(ctx context.Context, tx *sql.Tx, m Manifest, prior string, c policy.Change, now string) error {
	var previous string
	var held bool
	var priorVerdict policy.Verdict
	// Facts or evaluation dates may differ from the historical decision.
	// Retain both the old-policy replay and the immutable prior record.
	old, err := json.Marshal(c.Old)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT d.id,d.verdict,COALESCE(i.hold_reason<>'',0) AND i.cleared_at IS NULL
 FROM decisions d LEFT JOIN case_impacts i ON d.id=i.decision_id
 WHERE d.case_id=? AND d.policy_commit=? ORDER BY d.decided_at DESC,d.id DESC LIMIT 1`, c.ID, prior).Scan(&previous, &priorVerdict, &held)
	if errors.Is(err, sql.ErrNoRows) {
		// Bootstrap the established baseline only for the first replay. Later
		// runs link to the stored decision rather than replacing its trace.
		previous = digest([]byte("prior\x00" + m.RunID + "\x00" + c.ID))
		priorVerdict = c.Old.Verdict
		if _, err = tx.ExecContext(ctx, `INSERT INTO decisions(id,case_id,policy_commit,verdict,trace_json,decided_at) VALUES(?,?,?,?,?,?)`, previous, c.ID, prior, c.Old.Verdict, string(old), now); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	id := digest([]byte("decision\x00" + m.RunID + "\x00" + c.ID))
	trace, err := json.Marshal(c.New)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO decisions(id,case_id,previous_id,run_id,policy_commit,verdict,trace_json,decided_at) VALUES(?,?,?,?,?,?,?,?)`, id, c.ID, previous, m.RunID, m.CandidateCommit, c.New.Verdict, string(trace), now); err != nil {
		return err
	}
	reason := ""
	switch c.Group {
	case policy.Unclear:
		reason = "Missing facts require a human decision"
	case policy.NewlyEligible:
		reason = "Previous exclusion requires review under the expansion"
	case policy.LosingEligibility:
		reason = "Previous coverage requires review"
	default:
		if priorVerdict != c.Old.Verdict {
			reason = "Historical decision differs from the baseline replay"
		} else if held {
			reason = "Previous review is outstanding"
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO case_impacts(decision_id,group_name,hold_reason,old_trace_json) VALUES(?,?,?,?)`, id, c.Group, reason, string(old))
	return err
}

// ClearHold must be called after reviewer authorization. The authenticated
// identity and explanation are retained even after the decision is superseded.
func ClearHold(ctx context.Context, db *sqlite.DB, runID, caseID, reviewer, reason string) error {
	reviewer, reason = strings.TrimSpace(reviewer), strings.TrimSpace(reason)
	if reviewer == "" || reason == "" || len(reason) > 2048 {
		return ErrClearance
	}
	res, err := db.Writer().ExecContext(ctx, `UPDATE case_impacts SET cleared_by=?,clearance_reason=?,cleared_at=?
 WHERE cleared_at IS NULL AND hold_reason<>'' AND decision_id IN
 (SELECT id FROM decisions WHERE run_id=? AND case_id=?) AND EXISTS(SELECT 1`+activeRun+`)`, reviewer, reason, time.Now().UTC().Format(time.RFC3339Nano), runID, caseID, runID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrClearance
	}
	return nil
}

// CheckOutreach must run in the same write transaction as draft approval.
// Clearing a hold alone cannot turn an unknown verdict into eligibility.
func CheckOutreach(ctx context.Context, tx *sql.Tx, runID, caseID, decisionID string) error {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+activeRun+`) AND EXISTS(
 SELECT 1 FROM decisions d JOIN case_impacts i ON i.decision_id=d.id
 WHERE d.run_id=? AND d.case_id=? AND d.id=? AND d.verdict='eligible'
 AND (i.hold_reason='' OR i.cleared_at IS NOT NULL))`, runID, runID, caseID, decisionID).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrHeld
	}
	return nil
}
