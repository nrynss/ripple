// Package monitor polls one scheme's official source (see Source) and
// records evidence for classification. Live and historical validators and
// inboxes stay separate.
package monitor

import (
	"context"
	"crypto/tls"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sync"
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
	Limits    Limits
	// Source is the official publisher to poll. Nil defaults to PIB, for
	// direct PIB-only callers (see New); production workspace routing sets
	// it from the scheme and never relies on the default.
	Source Source
}

type Monitor struct {
	db      *sqlite.DB
	archive documents.Archive
	client  *http.Client
	clock   func() time.Time
	mode    string
	busy    chan struct{}
	limits  Limits
	source  Source
	// revisionsMu serializes monitored-document commits (record, read
	// side) against a revision freeze (write side). See FreezeRevisions.
	revisionsMu sync.RWMutex
	// The holder of busy owns these.
	next       time.Time // earliest next check
	nextSingle time.Time // earliest next release read on request
	quiet      time.Time // no requests at all before this
	tried      map[string]time.Time
}

func New(ctx context.Context, c Config) (*Monitor, error) {
	if c.DB == nil || c.Directory == "" {
		return nil, errors.New("monitor needs operations DB and document directory")
	}
	source := c.Source
	if source == nil {
		// Deliberate PIB default for direct PIB-only callers. Production
		// httpapi.Open refuses a scheme without an adapter, so a workspace
		// never silently falls back to PIB through this path.
		source = PIB
	}
	mode := Live
	// Replay transports are trusted fixture implementations matched to the
	// configured source; arbitrary transports with Replay:true remain the
	// caller's responsibility, as before.
	if fixture, ok := c.Transport.(replayTransport); ok {
		if !c.Replay {
			return nil, errors.New("historical transport requires replay mode")
		}
		if replayed := fixture.replaySource(); replayed == nil || replayed.Name() != source.Name() {
			return nil, errors.New("replay transport does not match the configured source")
		}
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
	transport := c.Transport
	if transport == nil && source.HTTP1Only() {
		// The gov.ie WAF challenges Go HTTP/2 clients, so speak HTTP/1.1.
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			clone := dt.Clone()
			clone.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
			clone.ForceAttemptHTTP2 = false
			// Clone inherits ALPN NextProtos ("h2" included) from the default
			// transport; pinning http/1.1 matters or the server speaks HTTP/2
			// frames to an HTTP/1.1 client (verified live against gov.ie).
			if clone.TLSClientConfig == nil {
				clone.TLSClientConfig = &tls.Config{}
			}
			clone.TLSClientConfig.NextProtos = []string{"http/1.1"}
			transport = clone
		}
	}
	client := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	m := &Monitor{db: c.DB, archive: documents.Archive(c.Directory), client: client, clock: c.Clock, mode: mode, busy: make(chan struct{}, 1), limits: c.Limits, source: source}
	return m, m.resume(ctx)
}

// Source returns the official publisher this monitor is configured to poll.
func (m *Monitor) Source() Source {
	if m == nil {
		return nil
	}
	return m.source
}

func (m *Monitor) key(target string) string { return m.mode + " " + target }

// scope is the storage key for checks, pending IDs and archived documents.
// Before scheme selection only PIB had a workspace, so keep its original
// keys (including rate limits and unread IDs) without rewriting any rows.
// Use the listing identity for other sources, as we do for listing cursors.
// Document.Mode stays the public Live or Historical value.
func (m *Monitor) scope() string {
	if m.source.Listing() == PIB.Listing() {
		return m.mode
	}
	return m.key(m.source.Listing())
}

// PIB sends the unquoted placeholder XXXXXXXX as the ETag of every page. It
// identifies nothing, and a cache honouring it would hide every later change.
var validETag = regexp.MustCompile(`^(W/)?"[!#-~]+"$`)

// fetch reuses archived listing bytes on 304. An unchanged listing does not
// imply unchanged articles, and an unavailable article must be retried.
func (m *Monitor) fetch(ctx context.Context, target string) ([]byte, string, error) {
	key := m.key(target)
	var etag, modified, previous string
	err := m.db.Reader().QueryRowContext(ctx, `SELECT etag,last_modified,document_sha256 FROM monitor_state WHERE source_url=?`, key).Scan(&etag, &modified, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, "", storageError{err}
	}
	if !validETag.MatchString(etag) {
		etag = ""
	}
	// A 304 is useless without the bytes it refers to.
	if etag != "" || modified != "" {
		if _, err := m.archive.Read(previous); err != nil {
			etag, modified = "", ""
		}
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
	if ua := m.source.UserAgent(); ua != "" {
		req.Header.Set("User-Agent", ua)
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
		if target == m.source.Listing() && m.mode == Historical {
			return nil, "", nil
		}
		return nil, "", fmt.Errorf("unexpected empty %s response", m.source.Name())
	case http.StatusNotModified:
		if etag == "" && modified == "" {
			return nil, "", errors.New("unexpected unconditional 304")
		}
		if body, err = m.archive.Read(previous); err != nil {
			return nil, "", storageError{err}
		}
		digest = previous
	case http.StatusOK:
		const limit = 4 << 20
		body, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
		if len(body) > limit {
			return nil, "", fmt.Errorf("%s response too large", m.source.Name())
		}
		if err == nil {
			if digest, err = m.archive.Put(body); err != nil {
				return nil, "", storageError{err}
			}
		}
		etag = res.Header.Get("ETag")
		modified = res.Header.Get("Last-Modified")
	case http.StatusTooManyRequests:
		return nil, "", errBackOff
	default:
		return nil, "", fmt.Errorf("%s returned %d", m.source.Name(), res.StatusCode)
	}
	if err != nil {
		return nil, "", err
	}
	_, err = m.db.Writer().ExecContext(ctx, `INSERT OR REPLACE INTO monitor_state
 (source_url,etag,last_modified,checked_at,document_sha256) VALUES (?,?,?,?,?)`, key, etag, modified, m.clock().Format(time.RFC3339Nano), digest)
	if err != nil {
		return nil, "", storageError{err}
	}
	return body, digest, nil
}

func (m *Monitor) refresh(ctx context.Context, c *Check) ([]Document, error) {
	body, digest, err := m.fetch(ctx, m.source.Listing())
	if err != nil {
		return nil, err
	}
	c.SucceededAt = m.clock()
	if digest == "" {
		return nil, nil
	}
	ids, err := m.source.IDs(body)
	var changes []Document
	if err != nil {
		c.Outcome = Review
		return m.record(ctx, changes, Document{ID: "listing", URL: m.source.Listing(), SHA256: digest, Status: Review})
	}
	c.Listed = len(ids)
	if _, err := m.db.Writer().ExecContext(ctx, resolve, m.scope(), "listing"); err != nil {
		return nil, err
	}
	if ids, err = m.carry(ctx, ids); err != nil {
		return nil, err
	}
	if ids, err = m.due(ctx, ids); err != nil {
		return nil, err
	}
	c.Remaining = len(ids)
	if n := m.limits.Releases; n > 0 && len(ids) > n {
		ids = ids[:n]
	}
	var failures []error
	for _, id := range ids {
		if err := pause(ctx, m.limits.Pause); err != nil {
			return changes, Incomplete{errors.Join(append(failures, err)...)}
		}
		m.tried[id] = m.clock()
		url, urlErr := m.source.DocumentURL(id)
		if urlErr != nil {
			c.Failed++
			c.Remaining--
			failures = append(failures, fmt.Errorf("release %s: %w", id, urlErr))
			continue
		}
		d := Document{Mode: m.mode, ID: id, URL: url, Status: Pending}
		body, d.SHA256, err = m.fetch(ctx, d.URL)
		if errors.As(err, new(storageError)) {
			return changes, errors.Join(append(failures, err)...) // the rest would fail too
		}
		if err != nil {
			c.Failed++
			c.Remaining--
			failures = append(failures, fmt.Errorf("release %s: %w", id, err))
			if errors.Is(err, errBackOff) {
				break
			}
			continue
		}
		d.Text, d.PublishedAt, err = m.source.Passage(id, body, m.mode == Historical)
		if err != nil {
			d.Status = Review
		}
		changes, err = m.record(ctx, changes, d)
		if err != nil {
			return changes, err
		}
		c.Remaining--
	}
	if len(failures) != 0 {
		return changes, Incomplete{errors.Join(failures...)}
	}
	return changes, nil
}

// VerifiedPassage re-extracts the public text from digest-checked archive
// bytes using this monitor's source. A matching text digest alone cannot
// bind a database row to its source.
func (m *Monitor) VerifiedPassage(d Document, archive documents.Archive) (string, error) {
	if !m.source.Canonical(d.ID, d.URL) {
		return "", errExtract
	}
	body, err := archive.Read(d.SHA256)
	if err != nil {
		return "", err
	}
	text, published, err := m.source.Passage(d.ID, body, d.Mode == Historical)
	if err != nil || text != d.Text || documents.Digest([]byte(text)) != d.TextSHA256 || !published.Equal(d.PublishedAt) {
		return "", errExtract
	}
	return text, nil
}

// resolve closes the review items of a source that can be read again.
const resolve = `UPDATE monitored_documents SET status='resolved' WHERE mode=? AND document_id=? AND passage=''`

// FreezeRevisions blocks new monitored-document records from committing
// until the returned release func is called, so a caller can make a
// freshness decision and its durable follow-up atomically with respect to
// monitored revisions: a record either committed before the freeze (and
// is visible to reads after it) or does not begin until release. Fetching
// and parsing still happen outside the freeze; only record's transaction
// waits, before it begins, so no partial transaction or database lock is
// held while waiting.
//
// The holder must not call Refresh, Release, Poll or record itself:
// record takes the read side of the same mutex, so a same-goroutine call
// would deadlock. The intended holder is the approval path, between its
// revision check and recording the approval; while held it must make no
// network calls (local database and archive reads are what approval
// already does). Release is idempotent and safe to call more than once.
// record is the sole writer of pending revision rows; refresh's resolve
// UPDATE touches only passage-empty rows and fetch writes monitor_state,
// both outside the freeze but unable to create a pending revision.
func (m *Monitor) FreezeRevisions() (release func()) {
	if m == nil {
		return func() {}
	}
	m.revisionsMu.Lock()
	var once sync.Once
	return func() { once.Do(m.revisionsMu.Unlock) }
}

func (m *Monitor) record(ctx context.Context, changes []Document, d Document) ([]Document, error) {
	// Read side of revisionsMu for the whole transaction: it either
	// commits before a waiting freeze holder reads, or does not begin
	// until the freeze is released (see FreezeRevisions).
	m.revisionsMu.RLock()
	defer m.revisionsMu.RUnlock()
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
	// Compare with the latest readable text only, so that restoring an earlier
	// version counts as a change. PIB pages differ on every request, so a page
	// that still cannot be read is the same open review item.
	latest := `SELECT text_sha256=? FROM monitored_documents WHERE mode=? AND document_id=? AND passage<>'' ORDER BY rowid DESC LIMIT 1`
	digest := d.TextSHA256
	if d.Status == Review {
		latest = `SELECT ? AND EXISTS(SELECT 1 FROM monitored_documents WHERE mode=? AND document_id=? AND passage='' AND status<>'resolved')`
		digest = "1"
	} else if _, err = tx.ExecContext(ctx, resolve, m.scope(), d.ID); err != nil {
		return changes, err
	}
	var known bool
	err = tx.QueryRowContext(ctx, latest, digest, m.scope(), d.ID).Scan(&known)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return changes, err
	}
	if known {
		d.Status = "duplicate"
	} else {
		// A repeat of identical bytes moves to the end as the newest row. An
		// amendment may cite a pending row, so readable text is replaced only by
		// readable text, which is pending again and keeps its first sighting.
		var first string
		var readable bool
		err = tx.QueryRowContext(ctx, `DELETE FROM monitored_documents WHERE mode=? AND document_id=? AND sha256=? AND (passage='' OR ?) RETURNING discovered_at,passage<>''`, m.scope(), d.ID, d.SHA256, d.Status == Pending).Scan(&first, &readable)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return changes, err
		}
		if readable {
			if d.DiscoveredAt, err = time.Parse(time.RFC3339Nano, first); err != nil {
				return changes, err
			}
		}
	}
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO monitored_documents(mode,document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status) VALUES(?,?,?,?,?,?,?,?,?)`,
		m.scope(), d.ID, d.URL, d.SHA256, d.TextSHA256, d.Text, d.PublishedAt.Format(time.RFC3339Nano), d.DiscoveredAt.Format(time.RFC3339Nano), d.Status)
	if err != nil {
		return changes, err
	}
	// A page that was readable before is kept, even if its bytes no longer parse.
	if n, err := res.RowsAffected(); err != nil {
		return changes, err
	} else if n == 0 {
		known = true
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM monitor_pending WHERE mode=? AND document_id=?`, m.scope(), d.ID); err != nil {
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
	return m.list(ctx, `SELECT document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status FROM monitored_documents WHERE mode=? ORDER BY rowid`, m.scope())
}

// PendingByID returns pending-row metadata for one document in this
// monitor's mode, rowid-ascending. It selects no passage text, so returned
// Documents always have an empty Text; callers needing the text itself use
// History or Find. It is the targeted probe for "what is the latest pending
// version of this release" without scanning every monitored passage.
func (m *Monitor) PendingByID(ctx context.Context, documentID string) ([]Document, error) {
	return m.list(ctx, `SELECT document_id,canonical_url,sha256,text_sha256,'',published_at,discovered_at,status FROM monitored_documents WHERE mode=? AND document_id=? AND status='pending' ORDER BY rowid`, m.scope(), documentID)
}

func (m *Monitor) list(ctx context.Context, query string, args ...any) ([]Document, error) {
	rows, err := m.db.Reader().QueryContext(ctx, query, args...)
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

// Recent returns the newest distinct documents, without repeated copies
// or review items that have since been read. Text
// is cut to its opening, since a live inbox gains many releases each day.
func (m *Monitor) Recent(ctx context.Context, limit int) ([]Document, error) {
	return m.list(ctx, `SELECT document_id,canonical_url,sha256,text_sha256,substr(passage,1,200),published_at,discovered_at,status
 FROM monitored_documents WHERE mode=? AND status NOT IN ('duplicate','resolved') ORDER BY rowid DESC LIMIT ?`, m.scope(), limit)
}

// Poll checks immediately, then periodically until cancellation. A check that
// comes too soon is retried once the limit allows, not a whole period later.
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
		if limited, ok := errors.AsType[Limited](err); ok {
			if err := pause(ctx, limited.RetryAfter); err != nil {
				return err
			}
			continue
		}
		observe(changes, err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
