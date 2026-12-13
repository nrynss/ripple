package history

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

func loadIntent(ctx context.Context, ops *sql.Tx, id string) (intent, error) {
	var i intent
	err := ops.QueryRowContext(ctx, `SELECT a.id,a.run_id,a.reviewer,a.effective_date,a.status,COALESCE(a.merged_commit,''),
 i.scheme,i.branch,i.base_commit,i.candidate_commit,i.prior_active,i.output_sha256,i.evaluator_sha256,i.dataset_sha256,i.evaluation_date,i.mode
 FROM approvals a JOIN activation_intents i ON a.id=i.approval_id WHERE a.id=?`, id).
		Scan(&i.ID, &i.RunID, &i.Reviewer, &i.EffectiveDate, &i.Status, &i.MergedCommit, &i.Scheme, &i.Branch, &i.Base, &i.Candidate, &i.Prior, &i.Output,
			&i.EvaluatorSHA256, &i.DatasetSHA256, &i.EvaluationDate, &i.Mode)
	if err == nil && (i.ID != i.Candidate || i.Reviewer == "") {
		return intent{}, ErrPreview
	}
	return i, err
}

// Only fast-forward the exact reviewed base. If main moved, resume checks
// for a prior successful merge before publishing or retiring the intent.
func (a *Activator) merge(ctx context.Context, id string) error {
	return a.locked(ctx, func(history, ops *sql.Tx) error {
		i, err := loadIntent(ctx, ops, id)
		if err != nil {
			return err
		}
		if i.Status != "intent" {
			return nil
		}
		main, err := head(ctx, history, "main")
		if err != nil {
			return err
		}
		if main != i.Base {
			// Tolerate another scheme's advance only while this scheme's
			// row is unchanged since the base; merging then combines both.
			unchanged, err := schemeUnchanged(ctx, history, i.Scheme, i.Base)
			if err != nil {
				return err
			}
			if !unchanged {
				return nil
			}
		}
		if err := a.verify(ctx, history, i); err != nil {
			return err
		}
		var merged string
		if err := history.QueryRowContext(ctx, "SELECT dolt_merge(?)", i.Branch).Scan(&merged); err != nil {
			return err
		}
		if main == i.Base && merged != i.Candidate {
			return ErrStaleBase
		}
		return nil
	})
}

// Publish only after the DoltLite transaction committed. Recording the
// merged hash and moving the effective pointer are one SQLite transaction.
func (a *Activator) resume(ctx context.Context, id string) (Approval, error) {
	if err := a.merge(ctx, id); err != nil {
		return Approval{}, err
	}
	var result Approval
	err := a.locked(ctx, func(history, ops *sql.Tx) error {
		i, err := loadIntent(ctx, ops, id)
		if err != nil {
			return err
		}
		if i.Status == "active" || i.Status == "superseded" || i.Status == "stale" {
			result = i.Approval
			return nil
		}
		if i.Status != "intent" && i.Status != "scheduled" {
			return ErrPreview
		}
		main, err := head(ctx, history, "main")
		if err != nil {
			return err
		}
		if main != i.Candidate {
			// Another scheme can advance main after the merge and before
			// publication or while waiting for the effective date. Require
			// both ancestry and unchanged content for the approved scheme.
			if i.Status == "scheduled" && i.MergedCommit != i.Candidate {
				return ErrStaleBase
			}
			var matches int
			if err := history.QueryRowContext(ctx, `SELECT count(*) FROM policies p
			 JOIN dolt_history_policies h ON p.scheme=h.scheme
			 WHERE h.commit_hash=? AND p.scheme=? AND p.policy_json=h.policy_json
			 AND p.fixtures_json=h.fixtures_json AND h.commit_hash IN (SELECT commit_hash FROM dolt_log)`, i.Candidate, i.Scheme).Scan(&matches); err != nil {
				return err
			}
			if matches != 1 {
				if i.Status != "intent" {
					return ErrStaleBase
				}
				// The reviewed base moved without a usable merge. Persist a
				// terminal audit record and leave the active pointer untouched.
				if _, err := ops.ExecContext(ctx, "UPDATE approvals SET status='stale' WHERE id=?", i.ID); err != nil {
					return err
				}
				i.Status = "stale"
				result = i.Approval
				return nil
			}
		}
		if err := a.verify(ctx, history, i); err != nil {
			return err
		}
		i.MergedCommit = i.Candidate
		i.Status = "scheduled"
		if a.Now().Format(time.DateOnly) >= i.EffectiveDate {
			res, err := ops.ExecContext(ctx, `UPDATE active_policies SET active_commit=?,approval_id=? WHERE scheme=? AND active_commit=?`, i.Candidate, i.ID, i.Scheme, i.Prior)
			if err != nil {
				return err
			}
			n, err := res.RowsAffected()
			if err != nil || n != 1 {
				return ErrStaleBase
			}
			if _, err := ops.ExecContext(ctx, `UPDATE approvals SET status='superseded' WHERE id=? AND status='active'
			 AND id IN (SELECT approval_id FROM activation_intents WHERE scheme=?)`, i.Prior, i.Scheme); err != nil {
				return err
			}
			i.Status = "active"
		}
		if _, err := ops.ExecContext(ctx, "UPDATE approvals SET status=?,merged_commit=? WHERE id=?", i.Status, i.MergedCommit, i.ID); err != nil {
			return err
		}
		result = i.Approval
		return nil
	})
	if err != nil {
		return Approval{}, err
	}
	return result, nil
}

// Reconcile resumes unfinished approvals at startup and on date changes.
// No human action is inferred from a branch or a run alone.
func (a *Activator) Reconcile(ctx context.Context) error {
	return a.reconcile(ctx, "")
}

// ReconcileScheme resumes only approvals whose pins and evidence belong
// to the scheme served by this activator.
func (a *Activator) ReconcileScheme(ctx context.Context, scheme string) error {
	if scheme == "" {
		return ErrPreview
	}
	return a.reconcile(ctx, scheme)
}

func (a *Activator) reconcile(ctx context.Context, scheme string) error {
	if err := a.init(ctx); err != nil {
		return err
	}
	// A missing intent is an integrity failure. Let resume report it even
	// when no scheme can be inferred from the record.
	rows, err := a.DB.Reader().QueryContext(ctx, `SELECT a.id FROM approvals a
 LEFT JOIN activation_intents i ON i.approval_id=a.id
 WHERE a.status IN ('intent','scheduled') AND (?='' OR i.scheme=? OR i.approval_id IS NULL)
 ORDER BY a.approved_at,a.id`, scheme, scheme)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		if _, err := a.resume(ctx, id); err != nil {
			result = errors.Join(result, err)
		}
	}
	return result
}

// Active deliberately never falls back to main, which can include a
// future-effective amendment. Before the first intent it returns sql.ErrNoRows.
func (a *Activator) Active(ctx context.Context, scheme string) (string, error) {
	var hash string
	err := a.DB.Reader().QueryRowContext(ctx, "SELECT active_commit FROM active_policies WHERE scheme=?", scheme).Scan(&hash)
	return hash, err
}
