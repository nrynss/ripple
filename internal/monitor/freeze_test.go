package monitor

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// freezeFixture serves the PIB listing and one release whose page body a
// test can switch. While armed it signals (once) as soon as the release
// page has been fetched, which is the step immediately before record.
type freezeFixture struct {
	mu      sync.Mutex
	body    string
	armed   atomic.Bool
	fetches atomic.Int32
	fetched chan struct{}
	once    sync.Once
}

func (f *freezeFixture) setBody(body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.body = body
}

func (f *freezeFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	switch r.URL.String() {
	case listing:
		return response(200, links), nil
	case release("123"):
		f.mu.Lock()
		body := f.body
		f.mu.Unlock()
		f.fetches.Add(1)
		if f.armed.Load() {
			f.once.Do(func() { close(f.fetched) })
		}
		return response(200, body), nil
	default:
		return response(404, ""), nil
	}
}

// While revisions are frozen a fetch may complete, but its record must
// not commit: PendingByID keeps showing only the text committed before
// the freeze. After release the same refresh commits the new version.
func TestFreezeRevisionsBlocksRecord(t *testing.T) {
	// A nil monitor's release is a no-op, like its other accessors.
	var none *Monitor
	releaseNone := none.FreezeRevisions()
	releaseNone()
	releaseNone()

	f := &freezeFixture{body: article, fetched: make(chan struct{})}
	m := open(t, t.TempDir(), f, nil)
	v1 := refresh(t, m, 1)[0]
	if v1.ID != "123" || v1.Text != "New policy" || v1.Status != Pending {
		t.Fatalf("v1: %+v", v1)
	}

	f.setBody(strings.Replace(article, "New", "Revised", 1))
	f.armed.Store(true)
	releaseFreeze := m.FreezeRevisions()
	defer releaseFreeze()

	done := make(chan error, 1)
	go func() {
		_, err := m.Refresh(t.Context())
		done <- err
	}()
	select {
	case <-f.fetched:
	case <-time.After(5 * time.Second):
		t.Fatal("revised page was not fetched while frozen")
	}
	fetches := f.fetches.Load()

	// Bounded poll: the fetch signal means record is the next step, so
	// this window gives the refresh every chance to (wrongly) commit.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		docs, err := m.PendingByID(t.Context(), "123")
		if err != nil || len(docs) != 1 || docs[0].TextSHA256 != v1.TextSHA256 {
			t.Fatalf("revision committed while frozen: %+v %v", docs, err)
		}
		if got := f.fetches.Load(); got != fetches {
			t.Fatalf("fetches while frozen: %d, want %d", got, fetches)
		}
		select {
		case err := <-done:
			t.Fatalf("refresh finished while frozen: %v", err)
		default:
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Double release must be a safe no-op, not a second unlock.
	releaseFreeze()
	releaseFreeze()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not finish after release")
	}
	docs, err := m.PendingByID(t.Context(), "123")
	if err != nil || len(docs) != 2 || docs[0].TextSHA256 != v1.TextSHA256 || docs[1].TextSHA256 == v1.TextSHA256 {
		t.Fatalf("pending after release: %+v %v", docs, err)
	}

	// The lock stays usable: a second freeze/release cycle, then a
	// refresh recording the same text as a duplicate.
	releaseAgain := m.FreezeRevisions()
	releaseAgain()
	releaseAgain()
	refresh(t, m, 0)
}

// A freeze is per monitor: holding the PIB monitor's freeze must not
// stop the Irish monitor (same database, different source) recording.
func TestFreezeRevisionsDoesNotBlockOtherSchemeMonitor(t *testing.T) {
	pib, irish, _, _ := sharedSourceMonitors(t)
	refresh(t, pib, 1)
	refresh(t, irish, 1)

	releaseFreeze := pib.FreezeRevisions()
	defer releaseFreeze()

	irish.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/`+irishFirstDoc+`/">Story</a>`), nil
		case irishDocumentURL(irishFirstDoc):
			return response(200, irishPage("First Story", "2026-12-10T09:30:00+01:00", "<p>Bravo revised body.</p>")), nil
		default:
			return response(404, ""), nil
		}
	})
	// Synchronous: this deadlocks (and times out) if the freeze were
	// shared across monitors rather than held per monitor.
	docs := refresh(t, irish, 1)
	if docs[0].Text != "First Story Bravo revised body." {
		t.Fatalf("irish revision: %+v", docs[0])
	}
	pending, err := irish.PendingByID(t.Context(), irishFirstDoc)
	if err != nil || len(pending) != 2 {
		t.Fatalf("irish pending: %+v %v", pending, err)
	}
	pibPending, err := pib.PendingByID(t.Context(), "123")
	if err != nil || len(pibPending) != 1 {
		t.Fatalf("pib pending changed by irish record: %+v %v", pibPending, err)
	}
	releaseFreeze()
}
