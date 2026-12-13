package monitor

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Release reads one official release by its source ID, for an amendment
// that has left the current listing. It returns the pending record of that
// text. One page that a person asked for does not count towards the limit
// on checks. It has its own shorter gap, never runs alongside a check, and
// returns Limited while the source wants fewer requests.
func (m *Monitor) Release(ctx context.Context, id string) (Document, error) {
	if m.mode != Live {
		return Document{}, errExtract
	}
	url, err := m.source.DocumentURL(id)
	if err != nil {
		return Document{}, errExtract
	}
	if err := m.turn(ctx); err != nil {
		return Document{}, err
	}
	defer func() { <-m.busy }()
	d := Document{Mode: m.mode, ID: id, URL: url, Status: Pending}
	body, digest, err := m.fetch(ctx, d.URL)
	m.nextSingle = time.Now().Add(m.limits.Single)
	m.backOff(err)
	if errors.Is(err, errBackOff) {
		return Document{}, errors.Join(err, Limited{max(time.Until(m.quiet), 0)})
	}
	if err != nil {
		return Document{}, err
	}
	d.SHA256 = digest
	var unread error
	if d.Text, d.PublishedAt, unread = m.source.Passage(id, body, false); unread != nil {
		d.Status = Review
	}
	if _, err = m.record(ctx, nil, d); err != nil {
		return Document{}, err
	}
	if unread != nil {
		return Document{}, unread
	}
	// The page varies between reads, so match the text and use the bytes first
	// archived for it. A repeat read is only recorded as a duplicate.
	return m.find(ctx, `document_id=? AND passage=? AND status='pending'`, id, d.Text)
}

// Find returns the pending record for one archived source.
func (m *Monitor) Find(ctx context.Context, digest string) (Document, error) {
	return m.find(ctx, `sha256=? AND status='pending'`, digest)
}

func (m *Monitor) find(ctx context.Context, where string, args ...any) (Document, error) {
	d := Document{Mode: m.mode}
	var published, discovered string
	err := m.db.Reader().QueryRowContext(ctx, `SELECT document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status
 FROM monitored_documents WHERE mode=? AND `+where+` ORDER BY julianday(discovered_at),rowid LIMIT 1`, append([]any{m.scope()}, args...)...).
		Scan(&d.ID, &d.URL, &d.SHA256, &d.TextSHA256, &d.Text, &published, &discovered, &d.Status)
	if errors.Is(err, sql.ErrNoRows) {
		return Document{}, errExtract
	}
	if err != nil {
		return Document{}, err
	}
	if d.PublishedAt, err = time.Parse(time.RFC3339Nano, published); err != nil {
		return Document{}, err
	}
	d.DiscoveredAt, err = time.Parse(time.RFC3339Nano, discovered)
	return d, err
}
