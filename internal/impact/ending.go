package impact

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/nrynss/keel/sqlite"
)

var errInactive = errors.New("impact: run no longer active")

// ending is the outcome of a run that has stopped.
type ending struct{ sandboxID, status, cleanup, digest, finished string }

// endings holds outcomes that the store has not accepted yet. Without it, a
// failed write would leave an ended run looking active, and a new run could
// start beside its sandbox. It is keyed by store because every Runner over one
// store must see it. A restart needs no copy, since Recover closes every
// unfinished run.
var endings = struct {
	sync.Mutex
	stores map[*sqlite.DB]map[string]ending
}{stores: map[*sqlite.DB]map[string]ending{}}

func (r *Runner) unsaved() map[string]ending {
	endings.Lock()
	defer endings.Unlock()
	return maps.Clone(endings.stores[r.DB])
}

func (r *Runner) hold(id string, end ending) {
	endings.Lock()
	defer endings.Unlock()
	if endings.stores[r.DB] == nil {
		endings.stores[r.DB] = map[string]ending{}
	}
	endings.stores[r.DB][id] = end
}

func (r *Runner) release(id string) {
	endings.Lock()
	defer endings.Unlock()
	delete(endings.stores[r.DB], id)
	if len(endings.stores[r.DB]) == 0 {
		delete(endings.stores, r.DB)
	}
}

// finish saves an ending, or keeps it in memory for Reconcile to save later.
// New runs are refused while one is kept.
func (r *Runner) finish(ctx context.Context, id string, end ending) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Block before the write when the sandbox may be live. Waiting for the
	// write to fail would let another run start in the meantime.
	if end.cleanup != "destroyed" {
		r.hold(id, end)
	}
	// Create may return a known ID alongside an error without invoking OnID.
	err := r.update(ctx, `UPDATE runs SET sandbox_id=NULLIF(?,''), status=?, cleanup_status=?,
 output_sha256=NULLIF(?,''), finished_at=? WHERE id=? AND status IN ('allocating','running')`,
		end.sandboxID, end.status, end.cleanup, end.digest, end.finished, id)
	if err == nil || errors.Is(err, errInactive) {
		r.release(id)
	} else {
		r.hold(id, end)
	}
	return err
}
