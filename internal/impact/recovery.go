package impact

import (
	"context"
	"errors"
	"time"

	"github.com/nrynss/keel/sandbox"
)

// ErrUnresolved refuses a new run while an earlier sandbox may still exist.
var ErrUnresolved = errors.New("impact: an earlier sandbox is unaccounted for")

// Run is bounded well below this, counting execution, cleanup and saving. An
// older unfinished record was abandoned, even if its process is still alive.
const runLimit = 5 * time.Minute

// A run is unresolved once it has ended without confirmed cleanup.
const unresolved = ` FROM runs r JOIN run_manifests m ON r.id=m.run_id
 WHERE m.mode=? AND r.cleanup_status IN ('pending','unknown') AND (r.finished_at IS NOT NULL OR r.started_at<?)`

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// settler is implemented by providers that can tell whether a create with no
// known ID, whose run ended at a given time, can still have a sandbox running.
type settler interface {
	Settled(ctx context.Context, ended time.Time) error
}

// Unresolved reports whether an ended run may have left a sandbox behind.
func (r *Runner) Unresolved(ctx context.Context) (bool, error) {
	if len(r.unsaved()) != 0 {
		return true, nil
	}
	var found bool
	err := r.DB.Reader().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+unresolved+")", r.mode(), stamp(time.Now().Add(-runLimit))).Scan(&found)
	return found, err
}

// Recover runs on startup before admitting work. Every unfinished run belongs
// to an earlier process, so it closes them all and then reconciles.
func (r *Runner) Recover(ctx context.Context) error {
	return r.reconcile(ctx, "9999")
}

// Reconcile is safe while other runs are active.
func (r *Runner) Reconcile(ctx context.Context) error {
	return r.reconcile(ctx, stamp(time.Now().Add(-runLimit)))
}

// reconcile never allocates or executes anything. Lost responses remain
// unknown even after a successful destroy. It returns nil only when every
// ended run of this mode is accounted for, by its sandbox ID or, where the
// create reply was lost, by the provider's own records.
func (r *Runner) reconcile(ctx context.Context, before string) error {
	runner, err := sandbox.NewRunner(sandbox.Config{Provider: r.Provider, CleanupTimeout: 20 * time.Second})
	if err != nil {
		return err
	}
	if _, err := r.DB.Writer().ExecContext(ctx, manifestsTable); err != nil {
		return err
	}
	for id, end := range r.unsaved() {
		if err := r.finish(ctx, id, end); err != nil && !errors.Is(err, errInactive) {
			return err
		}
	}
	// Only inspect IDs belonging to this provider mode. In particular the
	// in-memory replay provider cannot confirm deletion of a live sandbox.
	if _, err := r.DB.Writer().ExecContext(ctx, `UPDATE runs SET status='unknown',
 finished_at=?,cleanup_status=CASE WHEN coalesce(sandbox_id,'')='' THEN 'unknown' ELSE 'pending' END
 WHERE status IN ('allocating','running') AND started_at<? AND id IN (SELECT run_id FROM run_manifests WHERE mode=?)`,
		stamp(time.Now()), before, r.mode()); err != nil {
		return err
	}

	type run struct{ id, sandbox, finished string }
	var open []run
	rows, err := r.DB.Reader().QueryContext(ctx, "SELECT r.id,coalesce(r.sandbox_id,''),r.finished_at"+unresolved+" AND r.finished_at IS NOT NULL ORDER BY r.id", r.mode(), "")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var next run
		if err := rows.Scan(&next.id, &next.sandbox, &next.finished); err != nil {
			return err
		}
		open = append(open, next)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	var failures []error
	for _, run := range open {
		outcome := "destroyed"
		if run.sandbox == "" {
			outcome = "expired"
			err = r.settled(ctx, run.finished)
		} else {
			err = remove(ctx, runner, run.sandbox)
		}
		if err == nil {
			_, err = r.DB.Writer().ExecContext(ctx, `UPDATE runs SET cleanup_status=? WHERE id=? AND coalesce(sandbox_id,'')=? AND cleanup_status IN ('pending','unknown')`, outcome, run.id, run.sandbox)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func remove(ctx context.Context, runner *sandbox.Runner, id string) error {
	inspect, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	exists, err := runner.Inspect(inspect, id)
	if err != nil || !exists {
		return err
	}
	return runner.Destroy(ctx, id)
}

func (r *Runner) settled(ctx context.Context, finished string) error {
	provider, ok := r.Provider.(settler)
	if !ok {
		return ErrUnresolved
	}
	ended, err := time.Parse(time.RFC3339Nano, finished)
	if err != nil {
		return err
	}
	return provider.Settled(ctx, ended)
}
