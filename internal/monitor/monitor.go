// Package monitor polls the Press Information Bureau and records evidence for
// classification. Live and historical validators and inboxes stay separate.
package monitor

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/documents"
)

//go:embed *.sql
var migrations embed.FS

const (
	Live       = "Live"
	Historical = "Historical replay"
	Pending    = "pending"
	Review     = "needs_review"
)

type Document struct {
	ID, URL, SHA256, TextSHA256, Text string
	PublishedAt, DiscoveredAt         time.Time
	Mode, Status                      string
}

type Config struct {
	DB        *sqlite.DB
	Directory string
	Transport http.RoundTripper
	Clock     func() time.Time
	Replay    bool
}

type Monitor struct {
	db      *sqlite.DB
	archive documents.Archive
	client  *http.Client
	clock   func() time.Time
	mode    string
	busy    chan struct{}
}

func New(ctx context.Context, c Config) (*Monitor, error) {
	if c.DB == nil || c.Directory == "" {
		return nil, errors.New("monitor needs operations DB and document directory")
	}
	mode := Live
	if _, fixture := c.Transport.(replay); fixture && !c.Replay {
		return nil, errors.New("historical transport requires replay mode")
	}
	if c.Replay {
		if c.Transport == nil || c.Clock == nil {
			return nil, errors.New("replay needs fixture transport and clock")
		}
		mode = Historical
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	if err := sqlite.Migrate(ctx, c.DB, "monitor", migrations); err != nil {
		return nil, err
	}
	client := &http.Client{Transport: c.Transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Monitor{c.DB, documents.Archive(c.Directory), client, c.Clock, mode, make(chan struct{}, 1)}, nil
}

// fetch reuses archived listing bytes on 304. An unchanged listing does not
// imply unchanged articles, and an unavailable article must be retried.
func (m *Monitor) fetch(ctx context.Context, target string) ([]byte, string, error) {
	key := m.mode + " " + target
	var etag, modified, previous string
	err := m.db.Reader().QueryRowContext(ctx, `SELECT etag,last_modified,document_sha256 FROM monitor_state WHERE source_url=?`, key).Scan(&etag, &modified, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, "", err
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified != "" {
		req.Header.Set("If-Modified-Since", modified)
	}
	res, err := m.client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	var body []byte
	var digest string
	switch res.StatusCode {
	case http.StatusNoContent:
		if target == listing && m.mode == Historical {
			return nil, "", nil
		}
		return nil, "", errors.New("unexpected empty PIB response")
	case http.StatusNotModified:
		if etag == "" && modified == "" {
			return nil, "", errors.New("unexpected unconditional 304")
		}
		body, err = m.archive.Read(previous)
		digest = previous
	case http.StatusOK:
		const limit = 4 << 20
		body, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
		if len(body) > limit {
			return nil, "", errors.New("PIB response too large")
		}
		if err == nil {
			digest, err = m.archive.Put(body)
		}
		etag = res.Header.Get("ETag")
		modified = res.Header.Get("Last-Modified")
	default:
		return nil, "", fmt.Errorf("PIB returned %d", res.StatusCode)
	}
	if err != nil {
		return nil, "", err
	}
	_, err = m.db.Writer().ExecContext(ctx, `INSERT OR REPLACE INTO monitor_state
 (source_url,etag,last_modified,checked_at,document_sha256) VALUES (?,?,?,?,?)`, key, etag, modified, m.clock().Format(time.RFC3339Nano), digest)
	return body, digest, err
}

// Refresh returns only newly discovered changes. A partial failure leaves
// successful observations committed and returns them alongside the error.
func (m *Monitor) Refresh(ctx context.Context) ([]Document, error) {
	select {
	case m.busy <- struct{}{}:
		defer func() { <-m.busy }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	body, digest, err := m.fetch(ctx, listing)
	if err != nil || digest == "" {
		return nil, err
	}
	ids, err := releases(body)
	var changes []Document
	if err != nil {
		return m.record(ctx, changes, Document{ID: "listing", URL: listing, SHA256: digest, Status: Review})
	}
	var failures []error
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return changes, err
		}
		d := Document{Mode: m.mode, ID: id, URL: release(id), Status: Pending}
		body, d.SHA256, err = m.fetch(ctx, d.URL)
		if err != nil {
			failures = append(failures, fmt.Errorf("release %s: %w", id, err))
			continue
		}
		d.Text, d.PublishedAt, err = d.passage(body)
		if err != nil {
			d.Status = Review
		}
		changes, err = m.record(ctx, changes, d)
		if err != nil {
			return changes, err
		}
	}
	return changes, errors.Join(failures...)
}

func (d Document) passage(body []byte) (string, time.Time, error) {
	if d.Mode == Historical && d.ID == launchID && d.SHA256 == excerptSHA256 {
		return strings.TrimSpace(string(body)), launch, nil
	}
	return extract(body)
}

// VerifiedPassage re-extracts the public text from digest-checked archive bytes.
// A matching text digest alone cannot bind a database row to its source.
func (d Document) VerifiedPassage(archive documents.Archive) (string, error) {
	if !prid.MatchString(d.ID) || d.URL != release(d.ID) {
		return "", errExtract
	}
	body, err := archive.Read(d.SHA256)
	if err != nil {
		return "", err
	}
	text, published, err := d.passage(body)
	if err != nil || text != d.Text || documents.Digest([]byte(text)) != d.TextSHA256 || !published.Equal(d.PublishedAt) {
		return "", errExtract
	}
	return text, nil
}

func (m *Monitor) record(ctx context.Context, changes []Document, d Document) ([]Document, error) {
	d.Mode = m.mode
	d.DiscoveredAt = m.clock()
	d.TextSHA256 = documents.Digest([]byte(d.Text))
	// Malformed inputs do not all represent the same empty text.
	if d.Status == Review {
		d.TextSHA256 = documents.Digest([]byte("review:" + d.SHA256))
	}
	tx, err := m.db.BeginWrite(ctx)
	if err != nil {
		return changes, err
	}
	defer tx.Rollback()
	var known bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM monitored_documents WHERE mode=? AND document_id=? AND text_sha256=?)`, d.Mode, d.ID, d.TextSHA256).Scan(&known)
	if err != nil {
		return changes, err
	}
	if known {
		d.Status = "duplicate"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO monitored_documents(mode,document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`,
		d.Mode, d.ID, d.URL, d.SHA256, d.TextSHA256, d.Text, d.PublishedAt.Format(time.RFC3339Nano), d.DiscoveredAt.Format(time.RFC3339Nano), d.Status)
	if err != nil {
		return changes, err
	}
	if err = tx.Commit(); err != nil {
		return changes, err
	}
	if !known {
		changes = append(changes, d)
	}
	return changes, nil
}

// History includes all distinct source bytes, including presentation-only changes.
func (m *Monitor) History(ctx context.Context) ([]Document, error) {
	rows, err := m.db.Reader().QueryContext(ctx, `SELECT document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status FROM monitored_documents WHERE mode=? ORDER BY rowid`, m.mode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var docs []Document
	for rows.Next() {
		d := Document{Mode: m.mode}
		var published, discovered string
		if err := rows.Scan(&d.ID, &d.URL, &d.SHA256, &d.TextSHA256, &d.Text, &published, &discovered, &d.Status); err != nil {
			return nil, err
		}
		if d.PublishedAt, err = time.Parse(time.RFC3339Nano, published); err != nil {
			return nil, err
		}
		if d.DiscoveredAt, err = time.Parse(time.RFC3339Nano, discovered); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, rows.Err()
}

// Poll checks immediately, then periodically until cancellation.
func (m *Monitor) Poll(ctx context.Context, every time.Duration, observe func([]Document, error)) error {
	if every <= 0 || observe == nil {
		return errors.New("invalid polling settings")
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		changes, err := m.Refresh(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		observe(changes, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
