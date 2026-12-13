package monitor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Outcomes of a check. Partial means the listing was read, but at least one
// release was not. Review means the listing itself needs a person to look.
const (
	Running     = "running"
	OK          = "ok"
	Partial     = "partial"
	Unavailable = "unavailable"
	Interrupted = "interrupted"
	Failed      = "failed" // Ripple could not store what it read
)

// Limits bounds requests to the source. Zero values impose no limit.
type Limits struct {
	Interval time.Duration // minimum gap between the end of one check and the next
	Deadline time.Duration // longest a whole check may take
	Releases int           // releases read per check, with the rest left for later
	Pause    time.Duration // gap between release requests
	Recheck  time.Duration // how long a successfully read release is left alone
	Single   time.Duration // gap after a release that a person asked for
	BackOff  time.Duration // how long to send nothing after the source answers 429
}

// Limited reports that a check is running or finished too recently.
type Limited struct{ RetryAfter time.Duration }

// Incomplete reports that the listing was read but some releases were not.
// Everything that was read is committed.
type Incomplete struct{ Err error }

func (i Incomplete) Error() string { return "incomplete check: " + i.Err.Error() }
func (i Incomplete) Unwrap() error { return i.Err }

// storageError separates Ripple's own failures in fetch from the source's.
type storageError struct{ err error }

func (s storageError) Error() string { return "store source: " + s.err.Error() }
func (s storageError) Unwrap() error { return s.err }

func (l Limited) Error() string {
	return fmt.Sprintf("the source was checked recently, retry in %s", l.RetryAfter)
}

// Check describes the latest attempt to read the source.
type Check struct {
	StartedAt   time.Time `json:"started_at"`
	FinishedAt  time.Time `json:"finished_at,omitzero"`
	SucceededAt time.Time `json:"succeeded_at,omitzero"` // last time the listing was read
	Outcome     string    `json:"outcome"`
	Listed      int       `json:"listed"`
	Found       int       `json:"found"`
	Failed      int       `json:"failed"`
	Remaining   int       `json:"remaining"`
}

// Refresh reads the listing and any releases that are due, and returns only
// newly discovered changes. A partial failure leaves successful observations
// committed and returns them alongside the error. Every caller shares one set
// of limits, so a check that comes too soon returns Limited without a request.
func (m *Monitor) Refresh(ctx context.Context) ([]Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case m.busy <- struct{}{}:
		defer func() { <-m.busy }()
	default:
		return nil, Limited{max(m.limits.Interval, time.Second)}
	}
	if wait := time.Until(m.next); wait > 0 {
		return nil, Limited{wait}
	}
	c := Check{StartedAt: m.clock(), Outcome: Running}
	// Cancelling a write can return an error after it commits, which would leave
	// the check running forever. Neither status write follows the caller.
	if err := m.save(ctx, c); err != nil {
		return nil, err
	}
	run := ctx
	if m.limits.Deadline > 0 {
		var cancel context.CancelFunc
		run, cancel = context.WithTimeout(ctx, m.limits.Deadline)
		defer cancel()
	}
	changes, err := m.refresh(run, &c)
	m.next = time.Now().Add(m.limits.Interval)
	m.backOff(err)
	c.Found = len(changes)
	c.FinishedAt = m.clock()
	switch {
	case ctx.Err() != nil:
		c.Outcome = Interrupted
	case c.Outcome == Review && err == nil:
	case err == nil:
		c.Outcome = OK
	case run.Err() == nil && errors.As(err, new(storageError)):
		c.Outcome = Failed
	case c.SucceededAt.IsZero():
		c.Outcome = Unavailable
	case errors.As(err, new(Incomplete)):
		c.Outcome = Partial
	case run.Err() != nil: // out of time while storing a result
		c.Outcome = Partial
		err = Incomplete{err}
	default:
		c.Outcome = Failed
	}
	if saved := m.save(ctx, c); saved != nil {
		return changes, errors.Join(err, saved)
	}
	return changes, err
}

// backOff holds every request, scheduled or not, if the source asked for fewer.
func (m *Monitor) backOff(err error) {
	if errors.Is(err, errBackOff) && m.limits.BackOff > 0 {
		m.quiet = time.Now().Add(m.limits.BackOff)
		if m.quiet.After(m.next) {
			m.next = m.quiet
		}
	}
}

// turn takes the busy lock for a single release once the gap after the one
// before has passed. It waits without the lock, so checks can still run.
func (m *Monitor) turn(ctx context.Context) error {
	for {
		select {
		case m.busy <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		quiet, gap := time.Until(m.quiet), time.Until(m.nextSingle)
		if quiet <= 0 && gap <= 0 {
			return nil
		}
		<-m.busy
		if quiet > 0 {
			return Limited{quiet}
		}
		if err := pause(ctx, gap); err != nil {
			return err
		}
	}
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

func (m *Monitor) save(ctx context.Context, c Check) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := m.db.Writer().ExecContext(ctx, `INSERT INTO monitor_checks VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(mode) DO UPDATE SET started_at=excluded.started_at,finished_at=excluded.finished_at,outcome=excluded.outcome,
 listed=excluded.listed,found=excluded.found,failed=excluded.failed,remaining=excluded.remaining,
 succeeded_at=CASE excluded.succeeded_at WHEN '' THEN succeeded_at ELSE excluded.succeeded_at END`,
		m.scope(), stamp(c.StartedAt), stamp(c.FinishedAt), stamp(c.SucceededAt), c.Outcome, c.Listed, c.Found, c.Failed, c.Remaining)
	return err
}

// LastCheck returns nil if the source has never been checked.
func (m *Monitor) LastCheck(ctx context.Context) (*Check, error) {
	var c Check
	var started, finished, succeeded string
	err := m.db.Reader().QueryRowContext(ctx, `SELECT started_at,finished_at,succeeded_at,outcome,listed,found,failed,remaining FROM monitor_checks WHERE mode=?`, m.scope()).
		Scan(&started, &finished, &succeeded, &c.Outcome, &c.Listed, &c.Found, &c.Failed, &c.Remaining)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, v := range []struct {
		text string
		t    *time.Time
	}{{started, &c.StartedAt}, {finished, &c.FinishedAt}, {succeeded, &c.SucceededAt}} {
		if v.text == "" {
			continue
		}
		if *v.t, err = time.Parse(time.RFC3339Nano, v.text); err != nil {
			return nil, err
		}
	}
	return &c, nil
}

// resume settles a check cut off by a crash and keeps the live rate limit
// across restarts, so a restart loop cannot flood the source.
func (m *Monitor) resume(ctx context.Context) error {
	if _, err := m.db.Writer().ExecContext(ctx, `UPDATE monitor_checks SET outcome=? WHERE mode=? AND outcome=?`, Interrupted, m.scope(), Running); err != nil {
		return err
	}
	c, err := m.LastCheck(ctx)
	if err != nil || c == nil || m.mode != Live {
		return err
	}
	last := c.FinishedAt
	if last.Before(c.StartedAt) {
		last = c.StartedAt
	}
	// A clock that moved backwards must not block checks for longer.
	m.next = time.Now().Add(min(time.Until(last)+m.limits.Interval, m.limits.Interval))
	return nil
}

// How long an unread release is kept after it leaves the listing.
const keepPending = 72 * time.Hour

// carry remembers today's releases and adds unread ones from earlier listings.
func (m *Monitor) carry(ctx context.Context, ids []string) ([]string, error) {
	tx, err := m.db.BeginWrite(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := m.clock()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO monitor_pending SELECT ?,?,? WHERE NOT EXISTS(SELECT 1 FROM monitored_documents WHERE mode=? AND document_id=?)
 ON CONFLICT(mode,document_id) DO UPDATE SET listed_at=excluded.listed_at`, m.scope(), id, now.UTC().Format(time.RFC3339), m.scope(), id); err != nil {
			return nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM monitor_pending WHERE mode=? AND listed_at<?`, m.scope(), now.Add(-keepPending).UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT document_id FROM monitor_pending WHERE mode=? ORDER BY rowid`, m.scope())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	all := slices.Clone(ids)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		if !slices.Contains(ids, id) {
			all = append(all, id)
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return all, tx.Commit()
}

// due drops releases read successfully within the recheck period and puts the
// longest-untried first, so failing releases cannot hold up the others.
func (m *Monitor) due(ctx context.Context, ids []string) ([]string, error) {
	tried := make(map[string]time.Time, len(ids))
	var due []string
	for _, id := range ids {
		tried[id] = m.tried[id]
		url, urlErr := m.source.DocumentURL(id)
		if urlErr != nil {
			// refresh records it as a failed release; the rest can still go.
			due = append(due, id)
			continue
		}
		var checked string
		err := m.db.Reader().QueryRowContext(ctx, `SELECT s.checked_at FROM monitor_state s JOIN monitored_documents d
 ON d.mode=? AND d.document_id=? AND d.sha256=s.document_sha256 AND d.passage<>'' WHERE s.source_url=?`, m.scope(), id, m.key(url)).Scan(&checked)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			at, err := time.Parse(time.RFC3339Nano, checked)
			if err != nil {
				return nil, err
			}
			// A negative age means the clock was ahead when it was read.
			if age := m.clock().Sub(at); age >= 0 && age < m.limits.Recheck {
				continue
			}
			if at.After(tried[id]) {
				tried[id] = at
			}
		}
		due = append(due, id)
	}
	m.tried = tried // forget releases that left the listing
	slices.SortStableFunc(due, func(a, b string) int { return tried[a].Compare(tried[b]) })
	return due, nil
}

func pause(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
