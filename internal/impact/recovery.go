package impact

import (
	"context"
	"errors"
	"time"

	"github.com/nrynss/keel/sandbox"
)

// Recover runs on startup before admitting work. It never allocates or
// executes anything. Lost responses remain unknown even after a successful
// destroy. An unknown allocation with no ID needs operator reconciliation.
func (r *Runner) Recover(ctx context.Context) error {
	runner, err := sandbox.NewRunner(sandbox.Config{Provider: r.Provider, CleanupTimeout: 20 * time.Second})
	if err != nil {
		return err
	}
	if _, err := r.DB.Writer().ExecContext(ctx, manifestsTable); err != nil {
		return err
	}
	// Only inspect IDs belonging to this provider mode. In particular the
	// in-memory replay provider cannot confirm deletion of a live sandbox.
	if _, err := r.DB.Writer().ExecContext(ctx, `UPDATE runs SET status='unknown',
 finished_at=?,cleanup_status=CASE WHEN coalesce(sandbox_id,'')='' THEN 'unknown' ELSE 'pending' END
 WHERE status IN ('allocating','running') AND id IN (SELECT run_id FROM run_manifests WHERE mode=?)`,
		time.Now().UTC().Format(time.RFC3339Nano), r.mode()); err != nil {
		return err
	}

	rows, err := r.DB.Reader().QueryContext(ctx, `SELECT r.id,r.sandbox_id FROM runs r JOIN run_manifests m ON r.id=m.run_id
 WHERE m.mode=? AND r.cleanup_status='pending' AND r.sandbox_id<>'' ORDER BY r.id`, r.mode())
	if err != nil {
		return err
	}
	defer rows.Close()
	var failures []error
	for rows.Next() {
		var runID, id string
		if err := rows.Scan(&runID, &id); err != nil {
			return err
		}
		inspect, cancel := context.WithTimeout(ctx, 10*time.Second)
		exists, err := runner.Inspect(inspect, id)
		cancel()
		if err == nil && exists {
			err = runner.Destroy(ctx, id)
		}
		if err == nil {
			_, err = r.DB.Writer().ExecContext(ctx, `UPDATE runs SET cleanup_status='destroyed' WHERE id=? AND sandbox_id=? AND cleanup_status='pending'`, runID, id)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(append(failures, rows.Err())...)
}
