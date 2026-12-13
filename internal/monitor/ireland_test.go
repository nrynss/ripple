package monitor

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/store"
)

func openSource(t *testing.T, dir string, tr http.RoundTripper, clock func() time.Time, source Source) *Monitor {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return sourceMonitor(t, db, filepath.Join(dir, "documents"), tr, clock, source)
}

func sourceMonitor(t *testing.T, db *sqlite.DB, archive string, tr http.RoundTripper, clock func() time.Time, source Source) *Monitor {
	t.Helper()
	m, err := New(t.Context(), Config{DB: db, Directory: archive, Transport: tr, Clock: clock, Replay: clock != nil, Source: source})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func irishPage(title, datetime, rich string) string {
	return `<html><body><h1>` + title + `</h1><ul>` +
		`<li> Published on: <time datetime="` + datetime + `">date</time></li>` +
		`<li> Last updated on: <time datetime="2026-12-12T10:00:00+01:00">later</time></li></ul>` +
		`<div class="rich-text">` + rich + `</div></body></html>`
}

const irishFirstDoc = "first-story"
const irishFirstPage = `<html><body><h1>First Story</h1><ul><li> Published on: <time datetime="2026-12-10T09:30:00+01:00">10 December 2026</time></li></ul><div class="rich-text"><p>Alpha <b>first</b> body.</p><script>tracker()</script><p>Second paragraph.</p></div><div class="rich-text"><p>Ignored later block.</p></div></body></html>`

const irishFirstText = "First Story Alpha first body. Second paragraph."

var irishFirstPublished, _ = time.Parse(time.RFC3339, "2026-12-10T09:30:00+01:00")

func TestIrishReplayAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	excerpt, err := os.ReadFile("../../testdata/policy/ireland/doh-release-2023.txt")
	if err != nil {
		t.Fatal(err)
	}
	if documents.Digest(excerpt) != irishPinnedSHA256 {
		t.Fatal("pinned excerpt digest changed")
	}
	published, err := time.Parse(time.RFC3339, "2023-08-11T08:00:00+01:00")
	if err != nil || !published.Equal(irishPinnedPublished) {
		t.Fatal(published, err)
	}
	now := published.Add(-24 * time.Hour)
	clock := func() time.Time { return now }
	tr := IrishReplay(excerpt, clock)
	m := openSource(t, dir, tr, clock, Irish)
	refresh(t, m, 0)
	now = published.Add(time.Hour)
	d := refresh(t, m, 1)[0]
	if d.Mode != Historical || d.Status != Pending || d.ID != irishPinnedSlug || d.Text != strings.TrimSpace(string(excerpt)) || d.SHA256 != irishPinnedSHA256 || !d.PublishedAt.Equal(published) || !d.DiscoveredAt.Equal(now) {
		t.Fatalf("%+v", d)
	}
	if text, err := m.VerifiedPassage(d, m.archive); err != nil || text != d.Text {
		t.Fatalf("verified passage: %q %v", text, err)
	}
	if err := m.db.Close(); err != nil {
		t.Fatal(err)
	}
	m = openSource(t, dir, tr, clock, Irish)
	refresh(t, m, 0)
	history, err := m.History(t.Context())
	if err != nil || len(history) != 1 || history[0].SHA256 != d.SHA256 {
		t.Fatalf("%+v %v", history, err)
	}
	// An Irish replay cannot pose as a live monitor or as another source.
	if _, err := New(t.Context(), Config{DB: m.db, Directory: dir, Transport: tr, Source: Irish}); err == nil {
		t.Fatal("mislabelled replay")
	}
	if _, err := New(t.Context(), Config{DB: m.db, Directory: dir, Transport: tr, Clock: clock, Replay: true, Source: PIB}); err == nil {
		t.Fatal("Irish replay accepted for PIB")
	}
	if _, err := New(t.Context(), Config{DB: m.db, Directory: dir, Transport: PMJAYReplay(excerpt, clock), Clock: clock, Replay: true, Source: Irish}); err == nil {
		t.Fatal("PIB replay accepted for Irish")
	}
	// A replay transport without a clock fails instead of guessing.
	req, _ := http.NewRequest(http.MethodGet, irishListing, nil)
	if _, err := IrishReplay(excerpt, nil).RoundTrip(req); err == nil {
		t.Fatal("nil-clock replay served a listing")
	}
}

func TestIrishLiveListingAndExtraction(t *testing.T) {
	var requests []string
	tr := transport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		if r.Header.Get("User-Agent") != Irish.UserAgent() {
			t.Fatalf("request %s without the Irish user agent", r.URL)
		}
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/">View all press releases</a>
<a href="/en/department-of-health/press-releases/first-story/">First</a>
<a href="https://www.gov.ie/en/department-of-health/press-releases/first-story">First again, no slash</a>
<a href="/en/department-of-health/press-releases/second-story-2026/">Second</a>
<a href="/en/department-of-education/press-releases/other-story/">Other department</a>
<a href="https://evil.invalid/en/department-of-health/press-releases/evil-story/">Evil host</a>
<a href="http://www.gov.ie/en/department-of-health/press-releases/plain-story/">Plain HTTP</a>`), nil
		case irishDocumentURL(irishFirstDoc):
			return response(200, irishFirstPage), nil
		case irishDocumentURL("second-story-2026"):
			return response(200, irishPage("Second Story", "2026-12-11T08:00:00+01:00", "<p>Beta second body.</p>")), nil
		default:
			t.Fatalf("unexpected request %v", r.URL)
			return nil, nil
		}
	})
	m := openSource(t, t.TempDir(), tr, nil, Irish)
	docs := refresh(t, m, 2)
	want := map[string]string{
		irishFirstDoc:       irishFirstText,
		"second-story-2026": "Second Story Beta second body.",
	}
	for _, d := range docs {
		if d.Mode != Live || d.Status != Pending || d.URL != irishDocumentURL(d.ID) || d.Text != want[d.ID] {
			t.Fatalf("%+v", d)
		}
	}
	for _, d := range docs {
		if d.ID == irishFirstDoc && !d.PublishedAt.Equal(irishFirstPublished) {
			t.Fatalf("first published %v", d.PublishedAt)
		}
	}
	allowed := map[string]bool{irishListing: true, irishDocumentURL(irishFirstDoc): true, irishDocumentURL("second-story-2026"): true}
	for _, url := range requests {
		if !allowed[url] {
			t.Fatalf("requested a disallowed URL %s", url)
		}
	}
	if len(requests) != 3 {
		t.Fatalf("requests %v", requests)
	}
	refresh(t, m, 0)
}

func TestIrishReplacementPreservation(t *testing.T) {
	slug := irishFirstDoc
	body := irishFirstPage
	tr := transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/`+slug+`/">Story</a>`), nil
		case irishDocumentURL(slug):
			return response(200, body), nil
		default:
			t.Fatalf("unexpected request %v", r.URL)
			return nil, nil
		}
	})
	m := openSource(t, t.TempDir(), tr, nil, Irish)
	cited, err := m.Release(t.Context(), slug)
	if err != nil || cited.Text != irishFirstText || cited.Status != Pending {
		t.Fatalf("cited %+v %v", cited, err)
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
	secondPage := irishPage("First Story", "2026-12-10T09:30:00+01:00", "<p>Bravo revised body.</p>")
	secondText := "First Story Bravo revised body."
	body = secondPage
	refresh(t, m, 1)
	check("changed body")
	if docs, err := m.Recent(t.Context(), 9); err != nil || len(docs) != 2 || docs[0].Text != secondText || docs[1].Text != irishFirstText {
		t.Fatalf("recent after change %+v %v", docs, err)
	}
	// A page that differs only outside the release text is a duplicate.
	body = secondPage + "<footer>today</footer>"
	refresh(t, m, 0)
	check("presentation change")
	if docs, err := m.Recent(t.Context(), 9); err != nil || len(docs) != 2 || docs[0].Text != secondText {
		t.Fatalf("recent after presentation change %+v %v", docs, err)
	}
	// Restoring the cited text counts as a change again, beside the revision.
	body = irishFirstPage
	refresh(t, m, 1)
	check("restored text")
	if docs, err := m.Recent(t.Context(), 9); err != nil || len(docs) != 2 || docs[0].Text != irishFirstText || docs[1].Text != secondText {
		t.Fatalf("recent after restore %+v %v", docs, err)
	}
}

func TestIrishMalformedMarkup(t *testing.T) {
	// A release without a rich-text body needs review, once.
	tr := transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/broken-story/">Broken</a>`), nil
		case irishDocumentURL("broken-story"):
			return response(200, `<html><body><h1>Broken</h1><ul><li>Published on: <time datetime="2026-12-10T09:30:00+01:00">10 December 2026</time></li></ul><div>plain</div></body></html>`), nil
		default:
			t.Fatalf("unexpected request %v", r.URL)
			return nil, nil
		}
	})
	m := openSource(t, t.TempDir(), tr, nil, Irish)
	if d := refresh(t, m, 1)[0]; d.Status != Review || d.ID != "broken-story" || d.Text != "" {
		t.Fatalf("%+v", d)
	}
	refresh(t, m, 0)

	// A listing with no department release links needs review too.
	empty := openSource(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != irishListing {
			t.Fatalf("unexpected request %v", r.URL)
		}
		return response(200, "<html><body><p>Nothing listed.</p></body></html>"), nil
	}), nil, Irish)
	if d := refresh(t, empty, 1)[0]; d.ID != "listing" || d.URL != irishListing || d.Status != Review {
		t.Fatalf("%+v", d)
	}
	refresh(t, empty, 0)
}

func TestIrishRedirectRefused(t *testing.T) {
	var requests []string
	m := openSource(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		requests = append(requests, r.URL.String())
		res := response(302, "")
		res.Header.Set("Location", "https://evil.invalid/")
		return res, nil
	}), nil, Irish)
	if docs, err := m.Refresh(t.Context()); err == nil || len(docs) != 0 {
		t.Fatalf("docs %v err %v", docs, err)
	}
	if len(requests) != 1 || requests[0] != irishListing {
		t.Fatalf("followed a redirect: %v", requests)
	}
}

func TestIrishCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	entered := make(chan struct{})
	m := openSource(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		close(entered)
		<-r.Context().Done()
		return nil, r.Context().Err()
	}), nil, Irish)
	done := make(chan error)
	go func() { _, err := m.Refresh(ctx); done <- err }()
	<-entered
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if c := last(t, m); c.Outcome != Interrupted {
		t.Fatalf("%+v", c)
	}
}

func pibFixtureTransport() transport {
	return func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case listing:
			return response(200, links), nil
		case release("123"):
			return response(200, article), nil
		default:
			return response(404, ""), nil
		}
	}
}

func irishFixtureTransport() transport {
	return func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/`+irishFirstDoc+`/">First</a>`), nil
		case irishDocumentURL(irishFirstDoc):
			return response(200, irishFirstPage), nil
		default:
			return response(404, ""), nil
		}
	}
}

func sharedSourceMonitors(t *testing.T) (*Monitor, *Monitor, *sqlite.DB, string) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	archive := filepath.Join(dir, "documents")
	pib := sourceMonitor(t, db, archive, pibFixtureTransport(), nil, PIB)
	irish := sourceMonitor(t, db, archive, irishFixtureTransport(), nil, Irish)
	return pib, irish, db, archive
}

func TestCrossSchemeVerificationRefused(t *testing.T) {
	pib, irish, _, _ := sharedSourceMonitors(t)
	pibDoc := refresh(t, pib, 1)[0]
	irishDoc := refresh(t, irish, 1)[0]
	archive := pib.archive
	if text, err := pib.VerifiedPassage(pibDoc, archive); err != nil || text != pibDoc.Text {
		t.Fatalf("PIB doc under PIB monitor: %q %v", text, err)
	}
	if text, err := irish.VerifiedPassage(irishDoc, archive); err != nil || text != irishDoc.Text {
		t.Fatalf("Irish doc under Irish monitor: %q %v", text, err)
	}
	if _, err := pib.VerifiedPassage(irishDoc, archive); err == nil {
		t.Fatal("Irish doc accepted by PIB monitor")
	}
	if _, err := irish.VerifiedPassage(pibDoc, archive); err == nil {
		t.Fatal("PIB doc accepted by Irish monitor")
	}
	forgedIrish := irishDoc
	forgedIrish.URL = "https://evil.invalid/en/department-of-health/press-releases/" + irishFirstDoc + "/"
	if _, err := irish.VerifiedPassage(forgedIrish, archive); err == nil {
		t.Fatal("forged Irish origin accepted")
	}
	forgedPIB := pibDoc
	forgedPIB.URL = "https://evil.invalid/PressReleasePage.aspx?PRID=123&amp;lang=1&amp;reg=3"
	if _, err := pib.VerifiedPassage(forgedPIB, archive); err == nil {
		t.Fatal("forged PIB origin accepted")
	}
}

func TestSourceIndependentCursors(t *testing.T) {
	pib, irish, db, archive := sharedSourceMonitors(t)
	refresh(t, pib, 1)
	refresh(t, irish, 1)
	for _, source := range []Source{PIB, Irish} {
		var n int
		err := db.Reader().QueryRowContext(t.Context(), `SELECT count(*) FROM monitor_state WHERE source_url=?`, Live+" "+source.Listing()).Scan(&n)
		if err != nil || n != 1 {
			t.Fatalf("%s listing cursor rows %d, %v", source.Name(), n, err)
		}
	}
	// Restarting both monitors over the same store finds nothing new.
	pib2 := sourceMonitor(t, db, archive, pibFixtureTransport(), nil, PIB)
	irish2 := sourceMonitor(t, db, archive, irishFixtureTransport(), nil, Irish)
	refresh(t, pib2, 0)
	refresh(t, irish2, 0)
}

func TestIrishSlugAndOrigin(t *testing.T) {
	for _, id := range []string{"", "../x", "a/b", "a?b", "ABC", "-x", "x-", "a b", "a_b", "a//b", strings.Repeat("a", irishSlugMax+1)} {
		if _, err := Irish.DocumentURL(id); !errors.Is(err, errExtract) {
			t.Errorf("DocumentURL(%q) err %v", id, err)
		}
		if Irish.Canonical(id, irishDocumentURL(id)) {
			t.Errorf("Canonical accepted invalid slug %q", id)
		}
	}
	for id, url := range map[string]string{
		"a":                             irishDocumentURL("a"),
		"a-1":                           irishDocumentURL("a-1"),
		irishPinnedSlug:                 irishDocumentURL(irishPinnedSlug),
		"november-waiting-list-figures": irishDocumentURL("november-waiting-list-figures"),
		"2-million-investment-supports-ten-womens-health-research-projects": irishDocumentURL("2-million-investment-supports-ten-womens-health-research-projects"),
	} {
		got, err := Irish.DocumentURL(id)
		if err != nil || got != url || !Irish.Canonical(id, url) {
			t.Errorf("DocumentURL(%q) = %q, %v", id, got, err)
		}
	}
	if Irish.Canonical(irishFirstDoc, "https://evil.invalid/en/department-of-health/press-releases/"+irishFirstDoc+"/") ||
		Irish.Canonical(irishFirstDoc, "http://www.gov.ie/en/department-of-health/press-releases/"+irishFirstDoc+"/") ||
		Irish.Canonical(irishFirstDoc, irishDocumentURL(irishFirstDoc)+"extra") ||
		Irish.Canonical(irishFirstDoc, strings.TrimSuffix(irishDocumentURL(irishFirstDoc), "/")) {
		t.Error("Canonical accepted a non-canonical URL")
	}
	for _, body := range []string{
		`<a href="/en/department-of-health/press-releases/Bad_Slug/">bad</a>`,
		`<a href="/en/department-of-health/press-releases/has%20space/">bad</a>`,
		`<a href="/en/department-of-health/press-releases/valid-story/">ok</a><a href="/en/department-of-health/press-releases/bad--slug/">bad</a>`,
	} {
		if _, err := Irish.IDs([]byte(body)); !errors.Is(err, errExtract) {
			t.Errorf("IDs(%q) err %v", body, err)
		}
	}
	ids, err := Irish.IDs([]byte(`<a href="/en/department-of-health/press-releases/">index</a>
<a href="/en/department-of-health/press-releases/first-story/">one</a>
<a href="https://www.gov.ie/en/department-of-health/press-releases/first-story">dup</a>
<a href="http://www.gov.ie/en/department-of-health/press-releases/plain-story/">plain</a>
<a href="//evil.invalid/en/department-of-health/press-releases/evil-story/">evil</a>`))
	if err != nil || len(ids) != 1 || ids[0] != irishFirstDoc {
		t.Fatalf("IDs %v %v", ids, err)
	}
	if Irish.Name() != "Irish Department of Health" || !Irish.HTTP1Only() || Irish.UserAgent() == "" {
		t.Fatalf("Irish source identity %+v", Irish)
	}
	if PIB.Name() != "PIB" || PIB.HTTP1Only() || PIB.UserAgent() != "" || PIB.Listing() != listing {
		t.Fatalf("PIB source identity %+v", PIB)
	}
	// With no transport of its own, an Irish monitor speaks HTTP/1.1 only.
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	irishM, err := New(t.Context(), Config{DB: db, Directory: filepath.Join(dir, "documents"), Source: Irish})
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := irishM.client.Transport.(*http.Transport)
	if !ok || tr.ForceAttemptHTTP2 || tr.TLSNextProto == nil || len(tr.TLSNextProto) != 0 {
		t.Fatalf("Irish client transport %+v", irishM.client.Transport)
	}
	// ALPN must not offer h2 either, or gov.ie answers in HTTP/2 frames.
	if tr.TLSClientConfig == nil || len(tr.TLSClientConfig.NextProtos) != 1 || tr.TLSClientConfig.NextProtos[0] != "http/1.1" {
		t.Fatalf("Irish ALPN protos %+v", tr.TLSClientConfig)
	}
	pibM, err := New(t.Context(), Config{DB: db, Directory: filepath.Join(dir, "documents"), Source: PIB})
	if err != nil {
		t.Fatal(err)
	}
	if pibM.client.Transport != nil {
		t.Fatalf("PIB client transport %+v", pibM.client.Transport)
	}
}

func TestIrishExtractionFailures(t *testing.T) {
	nonUTF8 := string([]byte{0xff, 0xfe, 0xfd}) + irishPage("Broken Story", "2026-12-10T09:30:00+01:00", "<p>Body text.</p>")
	for name, body := range map[string]string{
		"missing h1":           `<html><body><ul><li>Published on: <time datetime="2026-12-10T09:30:00+01:00">10 December 2026</time></li></ul><div class="rich-text"><p>Body text.</p></div></body></html>`,
		"empty h1":             `<html><body><h1>   </h1><ul><li>Published on: <time datetime="2026-12-10T09:30:00+01:00">10 December 2026</time></li></ul><div class="rich-text"><p>Body text.</p></div></body></html>`,
		"missing published li": `<html><body><h1>Broken Story</h1><ul><li>Last updated on: <time datetime="2026-12-12T10:00:00+01:00">later</time></li></ul><div class="rich-text"><p>Body text.</p></div></body></html>`,
		"li without datetime":  `<html><body><h1>Broken Story</h1><ul><li>Published on: <time>10 December 2026</time></li></ul><div class="rich-text"><p>Body text.</p></div></body></html>`,
		"unparseable datetime": `<html><body><h1>Broken Story</h1><ul><li>Published on: <time datetime="not-a-date">10 December 2026</time></li></ul><div class="rich-text"><p>Body text.</p></div></body></html>`,
		"non-UTF8 body":        nonUTF8,
	} {
		t.Run(name, func(t *testing.T) {
			tr := transport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case irishListing:
					return response(200, `<a href="/en/department-of-health/press-releases/broken-story/">Broken</a>`), nil
				case irishDocumentURL("broken-story"):
					return response(200, body), nil
				default:
					t.Fatalf("unexpected request %v", r.URL)
					return nil, nil
				}
			})
			m := openSource(t, t.TempDir(), tr, nil, Irish)
			if d := refresh(t, m, 1)[0]; d.Status != Review || d.ID != "broken-story" || d.Text != "" {
				t.Fatalf("%+v", d)
			}
			refresh(t, m, 0)
		})
	}
}

func TestIrishLiveReleaseRejectsPinnedText(t *testing.T) {
	// The pinned plain text is only a historical replay body. In live mode
	// the HTML extraction must fail rather than yield a verified release.
	excerpt, err := os.ReadFile("../../testdata/policy/ireland/doh-release-2023.txt")
	if err != nil {
		t.Fatal(err)
	}
	tr := transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != irishDocumentURL(irishPinnedSlug) {
			t.Fatalf("unexpected request %v", r.URL)
			return nil, nil
		}
		return response(200, string(excerpt)), nil
	})
	m := openSource(t, t.TempDir(), tr, nil, Irish)
	d, err := m.Release(t.Context(), irishPinnedSlug)
	if !errors.Is(err, errExtract) {
		t.Fatalf("Release err %v, want extraction failure", err)
	}
	if d.Status == Pending || d.Text != "" || d.SHA256 != "" {
		t.Fatalf("Release yielded %+v", d)
	}
	history, err := m.History(t.Context())
	if err != nil || len(history) != 1 || history[0].ID != irishPinnedSlug || history[0].Status != Review || history[0].Text != "" {
		t.Fatalf("history %+v %v", history, err)
	}
	if _, err := m.VerifiedPassage(history[0], m.archive); err == nil {
		t.Fatal("pinned text verified as a live Irish release")
	}
}

func TestIrishReplaySourceMismatch(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	excerpt, err := os.ReadFile("../../testdata/policy/ireland/doh-release-2023.txt")
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Date(2023, 8, 12, 9, 0, 0, 0, time.UTC) }
	tr := IrishReplay(excerpt, clock)
	archive := filepath.Join(dir, "documents")
	// A nil Source defaults to PIB, so an Irish replay must be refused.
	if _, err := New(t.Context(), Config{DB: db, Directory: archive, Transport: tr, Clock: clock, Replay: true}); err == nil {
		t.Fatal("Irish replay accepted for the default PIB source")
	}
	// An Irish replay without replay mode must be refused.
	if _, err := New(t.Context(), Config{DB: db, Directory: archive, Transport: tr, Source: Irish}); err == nil {
		t.Fatal("Irish replay accepted outside replay mode")
	}
	if _, err := New(t.Context(), Config{DB: db, Directory: archive, Transport: tr, Clock: clock, Source: Irish}); err == nil {
		t.Fatal("Irish replay accepted outside replay mode with a clock")
	}
}

func TestSourceSwitchRetainsQueueAndChecks(t *testing.T) {
	pib, irish, db, archive := sharedSourceMonitors(t)
	ctx := t.Context()
	// Leave a numeric PIB release unread. It is also a valid Irish slug.
	ids := []string{"123", "456"}
	var requests []string
	pib.client.Transport = serve(&ids, &requests, func(string) *http.Response { return response(200, article) })
	pib.limits.Releases = 1
	refresh(t, pib, 1)
	before := last(t, pib)
	if before.Remaining != 1 {
		t.Fatalf("PIB check %+v", before)
	}
	// An accidental request to gov.ie for 456 would return 404.
	refresh(t, irish, 1)
	if got := last(t, pib); got != before {
		t.Fatalf("Irish refresh changed PIB summary: %+v", got)
	}
	// Now deliberately list the same ID in Ireland. Reading it there must
	// not consume the PIB queue entry.
	irish.client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case irishListing:
			return response(200, `<a href="/en/department-of-health/press-releases/456/">Other</a>`), nil
		case irishDocumentURL("456"):
			return response(200, irishFirstPage), nil
		default:
			t.Fatalf("unexpected URL %s", r.URL)
			return nil, nil
		}
	})
	ie := refresh(t, irish, 1)[0]
	ids = nil
	in := refresh(t, pib, 1)[0]
	if in.ID != "456" || ie.ID != in.ID || in.URL != release("456") || ie.URL != irishDocumentURL("456") {
		t.Fatalf("lost queued ID: %+v %+v", in, ie)
	}
	// The newer PIB document must not displace the Irish item at limit 1.
	irish = sourceMonitor(t, db, archive, irishFixtureTransport(), nil, Irish)
	recent, err := irish.Recent(ctx, 1)
	if err != nil || len(recent) != 1 || recent[0].URL != ie.URL || recent[0].Mode != Live {
		t.Fatalf("Irish inbox %+v, %v", recent, err)
	}
	history, err := irish.History(ctx)
	if err != nil || len(history) != 2 || history[0].ID != irishFirstDoc || history[1].URL != ie.URL {
		t.Fatalf("Irish history %+v, %v", history, err)
	}
	if _, err := pib.Find(ctx, ie.SHA256); !errors.Is(err, errExtract) {
		t.Fatalf("Irish digest visible to PIB: %v", err)
	}
}

func TestSourceSwitchPreservesRunningCheckAndListingReview(t *testing.T) {
	pib, _, db, archive := sharedSourceMonitors(t)
	ctx := t.Context()
	if err := pib.save(ctx, Check{StartedAt: time.Now(), Outcome: Running}); err != nil {
		t.Fatal(err)
	}
	irish := sourceMonitor(t, db, archive, irishFixtureTransport(), nil, Irish)
	if c, err := irish.LastCheck(ctx); err != nil || c != nil {
		t.Fatalf("inherited PIB check %+v, %v", c, err)
	}
	var outcome string
	if err := db.Reader().QueryRowContext(ctx, "SELECT outcome FROM monitor_checks WHERE mode=?", Live).Scan(&outcome); err != nil || outcome != Running {
		t.Fatalf("legacy PIB check %q, %v", outcome, err)
	}
	// Both sources fail with identical bytes. Both need a review item.
	broken := transport(func(*http.Request) (*http.Response, error) { return response(200, "bad listing"), nil })
	for _, m := range []*Monitor{pib, irish} {
		m.client.Transport = broken
		if d := refresh(t, m, 1)[0]; d.ID != "listing" || d.Status != Review {
			t.Fatalf("listing failure %+v", d)
		}
	}
	pib.client.Transport = pibFixtureTransport()
	refresh(t, pib, 1)
	recent, err := irish.Recent(ctx, 1)
	if err != nil || len(recent) != 1 || recent[0].URL != irishListing || recent[0].Status != Review {
		t.Fatalf("PIB recovery affected Irish listing %+v, %v", recent, err)
	}
}
