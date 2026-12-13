package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/documents"
)

// serve answers the listing with the given IDs and each release with page(id).
func serve(ids *[]string, requests *[]string, page func(id string) *http.Response) transport {
	return func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == listing {
			*requests = append(*requests, "listing")
			var b strings.Builder
			for _, id := range *ids {
				fmt.Fprintf(&b, `<a href="/PressReleaseDetail.aspx?PRID=%s">x</a>`, id)
			}
			if len(*ids) == 0 {
				b.WriteString(`<div class='norecord'>***No Release Found***</div>`)
			}
			return response(200, b.String()), nil
		}
		id := r.URL.Query().Get("PRID")
		*requests = append(*requests, id)
		return page(id), nil
	}
}

func last(t *testing.T, m *Monitor) Check {
	t.Helper()
	c, err := m.LastCheck(t.Context())
	if err != nil || c == nil {
		t.Fatal(c, err)
	}
	return *c
}

func TestEmptyListing(t *testing.T) {
	var ids, requests []string
	m := open(t, t.TempDir(), serve(&ids, &requests, nil), nil)
	if c, err := m.LastCheck(t.Context()); c != nil || err != nil {
		t.Fatal(c, err)
	}
	refresh(t, m, 0)
	if c := last(t, m); c.Outcome != OK || c.Listed != 0 || c.SucceededAt.IsZero() || c.FinishedAt.IsZero() {
		t.Fatalf("%+v", c)
	}
}

func TestPlaceholderETagIsIgnored(t *testing.T) {
	m := open(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("If-None-Match") != "" {
			t.Fatal("sent a placeholder validator")
		}
		res := response(200, article)
		if r.URL.String() == listing {
			res = response(200, links)
		}
		res.Header.Set("ETag", "XXXXXXXX")
		return res, nil
	}), nil)
	refresh(t, m, 1)
	refresh(t, m, 0)
}

func TestBoundedRotation(t *testing.T) {
	ids, requests := []string{"1", "2", "3"}, []string{}
	broken := true
	m := open(t, t.TempDir(), serve(&ids, &requests, func(id string) *http.Response {
		if id == "1" && broken {
			return response(404, "")
		}
		return response(200, article)
	}), nil)
	m.limits = Limits{Releases: 1, Recheck: time.Hour}
	if _, err := m.Refresh(t.Context()); err == nil {
		t.Fatal("hid a failed release")
	}
	if c := last(t, m); c.Outcome != Partial || c.Listed != 3 || c.Failed != 1 || c.Remaining != 2 {
		t.Fatalf("%+v", c)
	}
	// A failing release must not hold up the others.
	refresh(t, m, 1)
	refresh(t, m, 1)
	broken = false
	refresh(t, m, 1)
	// Everything was read within the recheck period.
	refresh(t, m, 0)
	if got := strings.Join(requests, " "); got != "listing 1 listing 2 listing 3 listing 1 listing" {
		t.Fatal(got)
	}
	m.limits.Recheck = 0
	refresh(t, m, 0)
	if got := requests[len(requests)-1]; got != "2" {
		t.Fatal("did not recheck the oldest release", got)
	}
}

func TestBackOff(t *testing.T) {
	ids, requests := []string{"1", "2"}, []string{}
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(429, "") }), nil)
	if _, err := m.Refresh(t.Context()); !errors.Is(err, errBackOff) || len(requests) != 2 {
		t.Fatal(err, requests)
	}
	if c := last(t, m); c.Outcome != Partial || c.Remaining != 1 {
		t.Fatalf("%+v", c)
	}
}

// PIB embeds a request ID in every page, so an unreadable page never repeats.
func TestUnreadablePageIsOneReviewItem(t *testing.T) {
	ids, requests := []string{"1"}, []string{}
	readable := false
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response {
		if readable {
			return response(200, article)
		}
		return response(200, fmt.Sprintf("<html>request %d", len(requests)))
	}), nil)
	refresh(t, m, 1)
	refresh(t, m, 0)
	readable = true
	refresh(t, m, 1)
	docs, err := m.Recent(t.Context(), 9)
	if err != nil || len(docs) != 1 || docs[0].Text != "New policy" {
		t.Fatalf("kept a resolved review %+v %v", docs, err)
	}
	readable = false
	refresh(t, m, 1)
	docs, err = m.Recent(t.Context(), 9)
	if err != nil || len(docs) != 2 || docs[0].Status != Review || docs[1].Text != "New policy" {
		t.Fatalf("%+v %v", docs, err)
	}
}

func TestRateLimitSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	ids, requests := []string{"1"}, []string{}
	tr := serve(&ids, &requests, func(string) *http.Response { return response(200, article) })
	limits := Limits{Interval: time.Hour}
	m := open(t, dir, tr, nil)
	m.limits = limits
	refresh(t, m, 1)
	var limited Limited
	if _, err := m.Refresh(t.Context()); !errors.As(err, &limited) || limited.RetryAfter <= 59*time.Minute {
		t.Fatal(err)
	}
	db := m.db
	m, err := New(t.Context(), Config{DB: db, Directory: string(m.archive), Transport: tr, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(t.Context()); !errors.As(err, &limited) || len(requests) != 2 {
		t.Fatal("restart lifted the limit", err, requests)
	}
	m.next = time.Time{}
	refresh(t, m, 0)
	if docs, err := m.Recent(t.Context(), 10); err != nil || len(docs) != 1 {
		t.Fatal("restart repeated a document", docs, err)
	}
	// A crash leaves the row running.
	if _, err := db.Writer().Exec(`UPDATE monitor_checks SET outcome=?`, Running); err != nil {
		t.Fatal(err)
	}
	if m, err = New(t.Context(), Config{DB: db, Directory: string(m.archive), Transport: tr}); err != nil || last(t, m).Outcome != Interrupted {
		t.Fatal(err)
	}
}

func hang(r *http.Request) (*http.Response, error) {
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestDeadlineAndCancellation(t *testing.T) {
	m := open(t, t.TempDir(), transport(hang), nil)
	m.limits.Deadline = 20 * time.Millisecond
	if _, err := m.Refresh(t.Context()); !errors.Is(err, context.DeadlineExceeded) || last(t, m).Outcome != Unavailable {
		t.Fatal(err)
	}
	m.limits.Deadline = 0
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error)
	entered := make(chan struct{})
	m.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		close(entered)
		return hang(r)
	})
	go func() { _, err := m.Refresh(ctx); done <- err }()
	<-entered
	// A second caller is turned away instead of queueing.
	if _, err := m.Refresh(t.Context()); !errors.As(err, new(Limited)) {
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || last(t, m).Outcome != Interrupted {
		t.Fatal(err)
	}
}

func TestListingReviewResolves(t *testing.T) {
	broken, n := true, 0
	m := open(t, t.TempDir(), transport(func(*http.Request) (*http.Response, error) {
		n++
		if broken {
			return response(200, fmt.Sprint("<html>layout ", n)), nil
		}
		return response(200, `<div class='norecord'>***No Release Found***</div>`), nil
	}), nil)
	refresh(t, m, 1)
	refresh(t, m, 0)
	broken = false
	refresh(t, m, 0)
	if docs, err := m.Recent(t.Context(), 9); err != nil || len(docs) != 0 {
		t.Fatal(docs, err)
	}
	broken = true
	refresh(t, m, 1)
}

func TestRestoredTextIsAChange(t *testing.T) {
	ids, requests := []string{"1"}, []string{}
	body := article
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, body) }), nil)
	refresh(t, m, 1)
	// An error page in between is not a change to the release.
	body = "<html>maintenance"
	refresh(t, m, 1)
	body = article
	refresh(t, m, 0)
	body = strings.Replace(article, "New", "Revised", 1)
	refresh(t, m, 1)
	body = article // the same bytes as the first read
	refresh(t, m, 1)
	refresh(t, m, 0)
	docs, err := m.Recent(t.Context(), 9)
	if err != nil || len(docs) != 2 || docs[0].Text != "New policy" || docs[0].Status != Pending || docs[1].Text != "Revised policy" {
		t.Fatalf("%+v %v", docs, err)
	}
}

func TestUnreadReleasesOutliveTheListing(t *testing.T) {
	ids, requests := []string{"1", "2", "3"}, []string{}
	down := map[string]bool{"2": true}
	now := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	m := open(t, t.TempDir(), serve(&ids, &requests, func(id string) *http.Response {
		if down[id] {
			return response(503, "")
		}
		return response(200, article)
	}), nil)
	m.clock = func() time.Time { return now }
	m.limits = Limits{Releases: 1, Recheck: time.Hour}
	refresh(t, m, 1)
	ids, now = nil, now.Add(2*time.Hour)
	// The backlog also survives a restart.
	m, err := New(t.Context(), Config{DB: m.db, Directory: string(m.archive), Transport: m.client.Transport, Clock: m.clock, Limits: m.limits})
	if err != nil {
		t.Fatal(err)
	}
	var incomplete Incomplete
	if _, err := m.Refresh(t.Context()); !errors.As(err, &incomplete) {
		t.Fatal(err)
	}
	refresh(t, m, 1)
	if c := last(t, m); c.Listed != 0 || c.Remaining != 1 {
		t.Fatalf("%+v", c)
	}
	// Release 2 is given up after the retention period.
	now = now.Add(keepPending)
	requests = nil
	refresh(t, m, 0)
	if got := strings.Join(requests, " "); got != "listing" {
		t.Fatal(got)
	}
}

func TestDeadlineDuringReleases(t *testing.T) {
	ids, requests := []string{"1", "2"}, []string{}
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, article) }), nil)
	// The pause before the first release outlasts the deadline.
	m.limits = Limits{Deadline: 500 * time.Millisecond, Pause: time.Hour}
	if _, err := m.Refresh(t.Context()); !errors.As(err, new(Incomplete)) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if c := last(t, m); c.Outcome != Partial || c.Remaining != 2 {
		t.Fatalf("%+v", c)
	}
}

func TestPollRetriesAndRecovers(t *testing.T) {
	calls := 0
	m := open(t, t.TempDir(), transport(func(*http.Request) (*http.Response, error) {
		if calls++; calls == 1 {
			return response(503, ""), nil
		}
		return response(200, `<div class='norecord'>***No Release Found***</div>`), nil
	}), nil)
	m.next = time.Now().Add(50 * time.Millisecond) // a check ran just before a restart
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var results []error
	_ = m.Poll(ctx, 100*time.Millisecond, func(_ []Document, err error) {
		if results = append(results, err); len(results) == 2 {
			cancel()
		}
	})
	if len(results) != 2 || results[0] == nil || results[1] != nil {
		t.Fatal(results)
	}
	// A limited first check waits for the limit, not for a whole period.
	m.next = time.Now().Add(50 * time.Millisecond)
	ctx, cancel = context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	checked := false
	_ = m.Poll(ctx, time.Hour, func([]Document, error) { checked = true; cancel() })
	if !checked {
		t.Fatal("limited check was dropped")
	}
}

func TestLostArchiveAndFastClock(t *testing.T) {
	ids, requests := []string{"1"}, []string{}
	conditional := false
	tr := serve(&ids, &requests, func(string) *http.Response { return response(200, article) })
	m := open(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		conditional = conditional || r.Header.Get("If-None-Match") != ""
		res, err := tr(r)
		res.Header.Set("ETag", `"v1"`)
		return res, err
	}), nil)
	m.limits.Recheck = time.Hour
	ahead := time.Now().Add(72 * time.Hour)
	m.clock = func() time.Time { return ahead }
	refresh(t, m, 1)
	m.clock = time.Now
	if err := os.RemoveAll(string(m.archive)); err != nil {
		t.Fatal(err)
	}
	refresh(t, m, 0)
	if conditional || len(requests) != 4 {
		t.Fatal("trusted a missing file or a future time", conditional, requests)
	}
}

func TestCancelledCheckIsNeverLeftRunning(t *testing.T) {
	for range 20 {
		ctx, cancel := context.WithCancel(t.Context())
		m := open(t, t.TempDir(), transport(hang), nil)
		time.AfterFunc(time.Millisecond, cancel)
		if _, err := m.Refresh(ctx); err == nil {
			t.Fatal("cancelled check succeeded")
		}
		if c, err := m.LastCheck(t.Context()); err != nil || c != nil && c.Outcome != Interrupted {
			t.Fatal(c, err)
		}
	}
}

func TestStorageFailureIsNotSuccess(t *testing.T) {
	for _, broken := range []bool{false, true} {
		ids, requests := []string{"1", "2"}, []string{}
		tr := serve(&ids, &requests, func(string) *http.Response { return response(200, article) })
		if broken {
			tr = func(*http.Request) (*http.Response, error) { return response(200, "<html>new layout"), nil }
		}
		m := open(t, t.TempDir(), tr, nil)
		if _, err := m.db.Writer().Exec(`CREATE TRIGGER full BEFORE INSERT ON monitored_documents BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
			t.Fatal(err)
		}
		if _, err := m.Refresh(t.Context()); err == nil || errors.As(err, new(Incomplete)) {
			t.Fatal(err)
		}
		if c := last(t, m); c.Outcome != Failed || !broken && c.Remaining != 2 {
			t.Fatalf("%+v", c)
		}
		if _, err := m.db.Writer().Exec(`DROP TRIGGER full`); err != nil {
			t.Fatal(err)
		}
		refresh(t, m, map[bool]int{false: 2, true: 1}[broken])
	}
}

func TestUnwritableStoreIsNotTheSourcesFault(t *testing.T) {
	ids, requests := []string{"1", "2"}, []string{}
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, article) }), nil)
	good := m.archive
	// A file where the directory should be fails for any user, even root.
	bad := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(bad, nil, 0600); err != nil {
		t.Fatal(err)
	}
	failed := func(wantRequests int) {
		t.Helper()
		requests = nil
		if _, err := m.Refresh(t.Context()); err == nil || errors.As(err, new(Incomplete)) {
			t.Fatal(err)
		}
		if c := last(t, m); c.Outcome != Failed || c.Failed != 0 || len(requests) != wantRequests {
			t.Fatalf("%+v %v", c, requests)
		}
	}
	m.archive = documents.Archive(bad)
	failed(1)
	m.archive = good
	for _, where := range []string{"", "WHEN NEW.source_url LIKE '%PRID%'"} {
		if _, err := m.db.Writer().Exec(`CREATE TRIGGER full BEFORE INSERT ON monitor_state ` + where + ` BEGIN SELECT RAISE(FAIL,'disk full'); END`); err != nil {
			t.Fatal(err)
		}
		failed(map[bool]int{true: 1, false: 2}[where == ""]) // stops at the first failure
		if _, err := m.db.Writer().Exec(`DROP TRIGGER full`); err != nil {
			t.Fatal(err)
		}
	}
	refresh(t, m, 2)
}

// An approval looks up the pending row its amendment cites, so nothing the
// monitor reads later may remove that row or change its text.
func TestCitedReleaseStaysPending(t *testing.T) {
	ids, requests := []string{"123"}, []string{}
	body := article
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, body) }), nil)
	cited, err := m.Release(t.Context(), "123")
	if err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		d, err := m.Find(t.Context(), cited.SHA256)
		if err != nil || d.Status != Pending || d.URL != cited.URL {
			t.Fatal(when, d, err)
		}
		if text, err := m.VerifiedPassage(d, m.archive); err != nil || text != cited.Text {
			t.Fatal(when, text, err)
		}
	}
	revised := strings.Replace(article, "New", "Revised", 1)
	for _, step := range []struct{ when, body string }{
		{"same bytes", article}, {"new presentation", article + "<footer>1</footer>"}, {"error page", "<html>down"},
		{"recovery", article + "<footer>2</footer>"}, {"revision", revised}, {"error page again", "<html>down"},
		{"restored", article}, {"revised again", revised}, {"restored with new bytes", article + "<footer>3</footer>"},
		{"revised once more", revised}, {"restored to the first bytes", article},
	} {
		body = step.body
		if _, err := m.Refresh(t.Context()); err != nil {
			t.Fatal(step.when, err)
		}
		check(step.when)
	}
	// Reading the release again cites the same source, not a second one.
	if d, err := m.Release(t.Context(), "123"); err != nil || d.SHA256 != cited.SHA256 {
		t.Fatal("cited another copy", d.SHA256, err)
	}
	// A later parser might fail on bytes that were readable before.
	if changes, err := m.record(t.Context(), nil, Document{ID: "123", URL: cited.URL, SHA256: cited.SHA256, Status: Review}); err != nil || len(changes) != 0 {
		t.Fatal(changes, err)
	}
	check("parser change")
}

func TestRepeatedErrorPageReopensReview(t *testing.T) {
	ids, requests := []string{"1"}, []string{}
	body := "<html>down"
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, body) }), nil)
	refresh(t, m, 1)
	body = article
	refresh(t, m, 1)
	body = "<html>down"
	refresh(t, m, 1)
	if docs, err := m.Recent(t.Context(), 9); err != nil || len(docs) != 2 || docs[0].Status != Review {
		t.Fatal(docs, err)
	}
}

// One page that a person asks for is outside the limits on checks.
func TestReleaseIsOutsideTheLimit(t *testing.T) {
	var ids, requests []string
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(200, article) }), nil)
	m.limits.Interval = time.Hour
	refresh(t, m, 0)
	next, before := m.next, last(t, m)
	if _, err := m.Release(t.Context(), "123"); err != nil || len(requests) != 2 {
		t.Fatal(err, requests)
	}
	if !m.next.Equal(next) || last(t, m) != before {
		t.Fatal("a release read changed the schedule or the last check")
	}
	if _, err := m.Refresh(t.Context()); !errors.As(err, new(Limited)) {
		t.Fatal(err)
	}
}

func TestSingleReadsArePaced(t *testing.T) {
	var ids, requests []string
	status := 200
	m := open(t, t.TempDir(), serve(&ids, &requests, func(string) *http.Response { return response(status, article) }), nil)
	m.limits = Limits{Single: 100 * time.Millisecond, BackOff: time.Hour}
	started := time.Now()
	for range 3 {
		if _, err := m.Release(t.Context(), "1"); err != nil {
			t.Fatal(err)
		}
	}
	if took := time.Since(started); took < 200*time.Millisecond {
		t.Fatal("reads were not spaced", took)
	}
	// The gap does not hold up checks.
	refresh(t, m, 0)
	status = 429
	if _, err := m.Release(t.Context(), "1"); !errors.Is(err, errBackOff) {
		t.Fatal(err)
	}
	sent := len(requests)
	if _, err := m.Release(t.Context(), "1"); !errors.As(err, new(Limited)) {
		t.Fatal(err)
	}
	if _, err := m.Refresh(t.Context()); !errors.As(err, new(Limited)) || len(requests) != sent {
		t.Fatal("sent a request after a 429", err)
	}
	// A 429 during a check holds single reads too.
	m.quiet, m.next, ids = time.Time{}, time.Time{}, []string{"2"}
	if _, err := m.Refresh(t.Context()); !errors.Is(err, errBackOff) {
		t.Fatal(err)
	}
	if _, err := m.Release(t.Context(), "1"); !errors.As(err, new(Limited)) {
		t.Fatal(err)
	}
	m.quiet, m.nextSingle = time.Time{}, time.Now().Add(time.Hour)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := m.Release(ctx, "1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
