package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/scheme"
)

func (st *schemeState) lacks(capability, reason string) {
	st.gaps = append(st.gaps, Gap{capability, reason})
}

func (st *schemeState) hasAmendment() bool { return st != nil && st.amendment.Load() != nil }

func (st *schemeState) current() history.Candidate {
	if st != nil {
		if c := st.amendment.Load(); c != nil {
			return c.candidate
		}
	}
	return history.Candidate{}
}

// active is the scheme state every new request binds to.
func (a *API) active() *schemeState { return a.activePtr.Load() }

func (a *API) hasAmendment() bool { return a.active().hasAmendment() }

func (a *API) current() history.Candidate { return a.active().current() }

// boundState resolves the state a request belongs to. A request may name the
// active scheme explicitly; any other scheme is stale and refused, even when
// its case or run IDs overlap the active scheme's.
func (a *API) boundState(w http.ResponseWriter, r *http.Request) (*schemeState, bool) {
	st := a.active()
	if st == nil {
		http.Error(w, "workspace unavailable", 503)
		return nil, false
	}
	if q := r.URL.Query().Get("scheme"); q != "" && q != st.scheme.ID {
		http.Error(w, "scheme mismatch: this workspace is serving "+st.scheme.ID, 409)
		return nil, false
	}
	return st, true
}

func (st *schemeState) extractionContext() context.Context {
	if e := st.extractionCtx.Load(); e != nil {
		return e.ctx
	}
	return nil
}

func (a *API) mirror(st *schemeState) {
	a.scheme = st.scheme
	a.monitor = st.monitor
	a.extractor = st.extractor
	a.translator = st.translator
	a.archive = st.archive
	a.amendment = &st.amendment
	a.extraction = st.extractionContext()
	if e := st.extractionCtx.Load(); e != nil {
		a.stopExtraction = e.stop
	}
	a.watch = st.watch.Load()
}

// buildState constructs one scheme's retained state. The history trust is
// per scheme (Store.Trust keys its suites by scheme), registered here so a
// later switch builds proposals against that scheme's reviewed suite.
func (a *API) buildState(ctx context.Context, s scheme.Scheme) (*schemeState, error) {
	a.history.Trust(s.ID, s.SuiteSHA256)
	st := &schemeState{owner: a, scheme: s, gaps: []Gap{}}
	var err error
	if a.mode == ModeReplay {
		err = a.prepareReplay(ctx, st)
	} else {
		err = a.prepareLive(ctx, st)
	}
	if err != nil {
		return nil, err
	}
	return st, nil
}

// activateState makes st the active state. The state's poller and, in live
// mode, its extraction context are started and freshened BEFORE the binding
// is published, so a request that binds to st can never observe a nil or
// cancelled watcher/extraction context from a state that is not ready yet
// (first activation) or still holds the previous activation's cancelled
// contexts (switch-back). The first live activation restores any saved
// draft; later activations only mint a fresh extraction context, because the
// retained state already holds its draft. On failure the partially started
// state is cleaned up and the previously active binding is left untouched;
// the caller (switchTo) is responsible for re-activating the old state.
func (a *API) activateState(st *schemeState) error {
	a.startPoller(st)
	if a.mode == ModeLive {
		if !st.restored {
			if err := a.openExtraction(st); err != nil {
				a.deactivateState(st)
				return err
			}
			st.restored = true
		} else if e := st.extractionCtx.Load(); e == nil || e.ctx == nil || e.ctx.Err() != nil {
			if e != nil && e.stop != nil {
				e.stop()
			}
			ctx, cancel := context.WithCancel(a.root)
			st.extractionCtx.Store(&extractionContext{ctx, cancel})
		}
	}
	a.activePtr.Store(st)
	a.mirror(st)
	return nil
}

// deactivateState stops a state's poller and extraction watcher. Work that
// captured the state keeps its own bookkeeping: a running preview finishes
// against its rows, and an in-flight extraction ends interrupted through its
// cancelled context while its saved draft stays retained for switch-back.
func (a *API) deactivateState(st *schemeState) {
	if w := st.watch.Load(); w != nil {
		if w.stop != nil {
			w.stop()
		}
		w.done.Wait()
	}
	if st.stopPoll != nil {
		st.stopPoll()
	}
	if e := st.extractionCtx.Load(); e != nil && e.stop != nil {
		e.stop()
	}
}

func (a *API) startPoller(st *schemeState) {
	ctx, cancel := context.WithCancel(a.root)
	w := &watcher{ctx: ctx, stop: cancel}
	if a.mode == ModeLive && a.live.PollEvery > 0 {
		w.every = a.live.PollEvery
	}
	// Publish the watcher only once every is set: bound readers may observe
	// it the moment it is stored.
	st.watch.Store(w)
	st.stopPoll = cancel
	if a.mode != ModeLive || a.live.PollEvery <= 0 {
		return
	}
	w.done.Go(func() {
		_ = st.monitor.Poll(w.ctx, w.every, func(found []monitor.Document, err error) {
			slog.Info("official source checked", "new", len(found), "error", err)
		})
	})
}

var errUnknownScheme = errors.New("unknown scheme")

// switchTo makes id the active scheme and returns its workspace view. The
// new state is built before the old one stops, the choice is persisted
// before the swap, and a persistence failure aborts the switch with the old
// scheme re-activated and still serving.
func (a *API) switchTo(ctx context.Context, id string) (workspaceView, error) {
	a.switchMu.Lock()
	defer a.switchMu.Unlock()
	target, err := a.registry.Get(id)
	if err != nil {
		return workspaceView{}, errUnknownScheme
	}
	cur := a.active()
	if cur != nil && cur.scheme.ID == id {
		return a.viewFor(ctx, cur)
	}
	a.statesMu.RLock()
	st, ok := a.states[id]
	a.statesMu.RUnlock()
	if !ok {
		st, err = a.buildState(ctx, target)
		if err != nil {
			return workspaceView{}, err
		}
	}
	if cur != nil {
		a.deactivateState(cur)
	}
	if _, err := a.db.Writer().ExecContext(ctx, `INSERT OR REPLACE INTO workspace_scheme VALUES(1,?)`, id); err != nil {
		if cur != nil {
			_ = a.activateState(cur)
		}
		return workspaceView{}, err
	}
	a.statesMu.Lock()
	a.states[id] = st
	a.statesMu.Unlock()
	if err := a.activateState(st); err != nil {
		if cur != nil {
			a.deactivateState(st)
			_ = a.activateState(cur)
			_, _ = a.db.Writer().ExecContext(ctx, `INSERT OR REPLACE INTO workspace_scheme VALUES(1,?)`, cur.scheme.ID)
		}
		return workspaceView{}, err
	}
	return a.viewFor(ctx, st)
}

func (a *API) switchScheme(w http.ResponseWriter, r *http.Request, _ Reviewer) {
	// The scheme query guard does not apply here: this endpoint is how a
	// stale tab legitimately moves. The body names the target instead.
	var req struct {
		Scheme string `json:"scheme"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.Scheme == "" {
		http.Error(w, "enter a scheme", 400)
		return
	}
	view, err := a.switchTo(r.Context(), req.Scheme)
	if errors.Is(err, errUnknownScheme) {
		http.Error(w, "unknown scheme", 400)
		return
	}
	if err != nil {
		http.Error(w, "scheme switch unavailable", 503)
		return
	}
	respond(w, 200, view)
}

type schemeInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Jurisdiction   string `json:"jurisdiction"`
	EvaluationDate string `json:"evaluation_date"`
}

// viewFor builds the workspace view for one bound state: the state's own
// gaps merged with the API-level sandbox gap, and the registry's schemes in
// ID order (a legacy single-scheme workspace lists its only scheme).
func (a *API) viewFor(ctx context.Context, st *schemeState) (workspaceView, error) {
	approved, err := a.approvedFor(ctx, st)
	if err != nil {
		return workspaceView{}, err
	}
	gaps := slices.Clone(st.gaps)
	a.gapsMu.Lock()
	if a.sandboxGap != "" {
		gaps = append(gaps, Gap{"sandbox", a.sandboxGap})
	}
	a.gapsMu.Unlock()
	if gaps == nil {
		gaps = []Gap{}
	}
	listed := a.registry.List()
	schemes := make([]schemeInfo, 0, len(listed))
	for _, s := range listed {
		schemes = append(schemes, schemeInfo{ID: s.ID, Name: s.Name, Jurisdiction: s.Jurisdiction, EvaluationDate: s.EvaluationDate})
	}
	return workspaceView{
		Mode:           a.mode,
		Scheme:         st.scheme.ID,
		Name:           st.scheme.Name,
		Jurisdiction:   st.scheme.Jurisdiction,
		EvaluationDate: st.scheme.EvaluationDate,
		Schemes:        schemes,
		Amendment:      st.hasAmendment(),
		Approved:       approved,
		Unavailable:    gaps,
	}, nil
}

func (a *API) tableExists(ctx context.Context, name string) bool {
	var n int
	err := a.db.Reader().QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&n)
	return err == nil && n != 0
}

// approvedFor reports an active or scheduled approval of this state. Older
// approvals recorded before activation intents existed belong to PM-JAY, the
// only scheme a pre-scheme workspace could serve.
func (a *API) approvedFor(ctx context.Context, st *schemeState) (bool, error) {
	var approved bool
	if !a.tableExists(ctx, "activation_intents") {
		err := a.db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approvals WHERE status IN ('active','scheduled'))`).Scan(&approved)
		return approved, err
	}
	err := a.db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approvals a WHERE a.status IN ('active','scheduled')
	 AND (EXISTS(SELECT 1 FROM activation_intents i WHERE i.approval_id=a.id AND i.scheme=?)
	      OR (?='pmjay' AND NOT EXISTS(SELECT 1 FROM activation_intents i WHERE i.approval_id=a.id))))`, st.scheme.ID, st.scheme.ID).Scan(&approved)
	return approved, err
}

// decided reports whether a person has approved an amendment for this state.
// An approval without an activation intent predates scheme selection and is
// PM-JAY's.
func (st *schemeState) decided(ctx context.Context, except string) (bool, error) {
	a := st.api()
	var decided bool
	if !a.tableExists(ctx, "activation_intents") {
		if err := a.db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approvals WHERE id<>?)`, except).Scan(&decided); err != nil {
			return false, err
		}
		return decided, nil
	}
	err := a.db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM approvals a WHERE a.id<>?
	 AND (EXISTS(SELECT 1 FROM activation_intents i WHERE i.approval_id=a.id AND i.scheme=?)
	      OR (?='pmjay' AND NOT EXISTS(SELECT 1 FROM activation_intents i WHERE i.approval_id=a.id))))`, except, st.scheme.ID, st.scheme.ID).Scan(&decided)
	return decided, err
}

func (st *schemeState) api() *API { return st.owner }

func hasColumn(ctx context.Context, db *sqlite.DB, table, column string) (bool, error) {
	rows, err := db.Reader().QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var dflt any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return false, err
		}
		if name == column {
			return true, nil
		}
	}
	return false, rows.Err()
}

// schemeMigrated reports whether table already has the scheme-scoped shape:
// a scheme column AND a unique index covering exactly want, in order. The
// column alone is not proof: a crash (in older binaries, mid-rebuild) or a
// hand-edited table can carry the column with the pre-#68 unique constraint,
// and treating that as migrated would silently keep keys scheme-global. The
// index is inspected through PRAGMA index_list/index_info, which also sees
// the autoindex backing a UNIQUE(...) constraint.
func schemeMigrated(ctx context.Context, db *sqlite.DB, table string, want []string) (bool, error) {
	has, err := hasColumn(ctx, db, table, "scheme")
	if err != nil || !has {
		return has, err
	}
	rows, err := db.Reader().QueryContext(ctx, `PRAGMA index_list(`+table+`)`)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return false, err
	}
	var indexes []string
	for rows.Next() {
		// index_list yields (seq, name, unique, origin, partial); scan by
		// position so a driver returning extra columns still works.
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return false, err
		}
		name, _ := vals[1].(string)
		unique, _ := vals[2].(int64)
		if name != "" && unique == 1 {
			indexes = append(indexes, name)
		}
	}
	// Exhaust index_list before querying index_info. The pool may only
	// have one reader, held by rows until it reaches EOF.
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, name := range indexes {
		info, err := db.Reader().QueryContext(ctx, `PRAGMA index_info("`+strings.ReplaceAll(name, `"`, `""`)+`")`)
		if err != nil {
			return false, err
		}
		var got []string
		for info.Next() {
			var seqno, cid int
			var col string
			if err := info.Scan(&seqno, &cid, &col); err != nil {
				info.Close()
				return false, err
			}
			got = append(got, col)
		}
		err = info.Err()
		info.Close()
		if err != nil {
			return false, err
		}
		if slices.Equal(got, want) {
			return true, nil
		}
	}
	return false, nil
}

// rebuildSchemeTable replaces table with its v2 shape in ONE write
// transaction: any crash before commit rolls back to the intact old schema
// and the next Open re-detects and retries, instead of bricking on a
// half-created v2 table or abandoning its rows. A leftover v2 table from an
// older binary (which rebuilt non-atomically) is dropped first inside the
// same transaction; its rows were never the live table's, so discarding
// them is the recovery the old code omitted by abandoning them silently.
// insert copies old rows into v2, backfilling scheme where the old table
// has no scheme column of its own.
func rebuildSchemeTable(ctx context.Context, db *sqlite.DB, table, createV2, insert string) error {
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS ` + table + `_v2`,
		createV2,
		insert,
		`DROP TABLE ` + table,
		`ALTER TABLE ` + table + `_v2 RENAME TO ` + table,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// migratePreviewOwners brings preview_owners to its scheme-scoped shape. A
// pre-#68 table has no scheme column: it is rebuilt with scheme='pmjay',
// because such a workspace only ever served PM-JAY. Rows and their request
// keys survive; the same key then also works under another scheme.
func migratePreviewOwners(ctx context.Context, db *sqlite.DB) error {
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS preview_owners (id TEXT PRIMARY KEY NOT NULL,tenant TEXT NOT NULL,reviewer TEXT NOT NULL,request_key TEXT NOT NULL,scheme TEXT NOT NULL,UNIQUE(tenant,reviewer,scheme,request_key))`); err != nil {
		return err
	}
	migrated, err := schemeMigrated(ctx, db, "preview_owners", []string{"tenant", "reviewer", "scheme", "request_key"})
	if err != nil || migrated {
		return err
	}
	has, err := hasColumn(ctx, db, "preview_owners", "scheme")
	if err != nil {
		return err
	}
	insert := `INSERT INTO preview_owners_v2(id,tenant,reviewer,request_key,scheme) SELECT id,tenant,reviewer,request_key,'pmjay' FROM preview_owners`
	if has {
		insert = `INSERT INTO preview_owners_v2(id,tenant,reviewer,request_key,scheme) SELECT id,tenant,reviewer,request_key,scheme FROM preview_owners`
	}
	return rebuildSchemeTable(ctx, db, "preview_owners",
		`CREATE TABLE preview_owners_v2 (id TEXT PRIMARY KEY NOT NULL,tenant TEXT NOT NULL,reviewer TEXT NOT NULL,request_key TEXT NOT NULL,scheme TEXT NOT NULL,UNIQUE(tenant,reviewer,scheme,request_key))`,
		insert)
}

// migrateExtractions brings extractions to its scheme-scoped shape, with the
// same PM-JAY backfill as preview_owners for tables created before #68.
func migrateExtractions(ctx context.Context, db *sqlite.DB) error {
	w := db.Writer()
	if _, err := w.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS extractions (
 id TEXT PRIMARY KEY NOT NULL, reviewer TEXT NOT NULL, scheme TEXT NOT NULL, request_key TEXT NOT NULL,
 release_id TEXT NOT NULL, effective_from TEXT NOT NULL,
 status TEXT NOT NULL, stage TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
 source_sha256 TEXT NOT NULL DEFAULT '', candidate_json TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '',
 UNIQUE(reviewer,scheme,request_key))`); err != nil {
		return err
	}
	migrated, err := schemeMigrated(ctx, db, "extractions", []string{"reviewer", "scheme", "request_key"})
	if err != nil || migrated {
		return err
	}
	has, err := hasColumn(ctx, db, "extractions", "scheme")
	if err != nil {
		return err
	}
	schemeExpr := `'pmjay'`
	if has {
		schemeExpr = `scheme`
	}
	return rebuildSchemeTable(ctx, db, "extractions",
		`CREATE TABLE extractions_v2 (
 id TEXT PRIMARY KEY NOT NULL, reviewer TEXT NOT NULL, scheme TEXT NOT NULL, request_key TEXT NOT NULL,
 release_id TEXT NOT NULL, effective_from TEXT NOT NULL,
 status TEXT NOT NULL, stage TEXT NOT NULL, reason TEXT NOT NULL DEFAULT '',
 source_sha256 TEXT NOT NULL DEFAULT '', candidate_json TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '',
 UNIQUE(reviewer,scheme,request_key))`,
		`INSERT INTO extractions_v2(id,reviewer,scheme,request_key,release_id,effective_from,status,stage,reason,source_sha256,candidate_json,started_at,finished_at)
		 SELECT id,reviewer,`+schemeExpr+`,request_key,release_id,effective_from,status,stage,reason,source_sha256,candidate_json,started_at,finished_at FROM extractions`)
}
