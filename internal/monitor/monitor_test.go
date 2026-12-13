package monitor

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/store"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func open(t *testing.T, dir string, tr http.RoundTripper, clock func() time.Time) *Monitor {
	t.Helper()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, err := New(t.Context(), Config{DB: db, Directory: filepath.Join(dir, "documents"), Transport: tr, Clock: clock, Replay: clock != nil})
	if err != nil {
		t.Fatal(err)
	}
	return m
}
func refresh(t *testing.T, m *Monitor, n int) []Document {
	t.Helper()
	docs, err := m.Refresh(t.Context())
	if err != nil || len(docs) != n {
		t.Fatalf("got %d documents and %v, want %d", len(docs), err, n)
	}
	return docs
}
func TestReplayAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	excerpt, err := os.ReadFile("../../testdata/policy/pib-2069177.txt")
	if err != nil {
		t.Fatal(err)
	}
	now := launch.Add(-24 * time.Hour)
	clock := func() time.Time { return now }
	tr := PMJAYReplay(excerpt, clock)
	m := open(t, dir, tr, clock)
	refresh(t, m, 0)
	now = launch.Add(time.Hour)
	d := refresh(t, m, 1)[0]
	if d.Mode != Historical || d.Status != Pending || d.ID != launchID || d.Text != strings.TrimSpace(string(excerpt)) || d.SHA256 != documents.Digest(excerpt) || !d.PublishedAt.Equal(launch) || !d.DiscoveredAt.Equal(now) {
		t.Fatalf("%+v", d)
	}
	if err := m.db.Close(); err != nil {
		t.Fatal(err)
	}
	m = open(t, dir, tr, clock)
	refresh(t, m, 0)
	history, err := m.History(t.Context())
	if err != nil || len(history) != 1 || history[0].SHA256 != d.SHA256 {
		t.Fatalf("%+v %v", history, err)
	}
	// The fixed clock gives all three times the same value.
	if c := last(t, m); c.Outcome != OK || !c.StartedAt.Equal(now) || !c.FinishedAt.Equal(now) || !c.SucceededAt.Equal(now) {
		t.Fatalf("%+v", c)
	}
	if _, err := New(t.Context(), Config{DB: m.db, Directory: dir, Transport: tr}); err == nil {
		t.Fatal("mislabelled replay")
	}
}

const links = `<a href="/PressReleaseDetail.aspx?PRID=123">Article</a>
<a href="/PressReleasePage.aspx?PRID=123&amp;lang=1">alias</a>
<a href="//evil.invalid/PressReleasePage.aspx?PRID=456">other</a>
<a href="https://www.pib.gov.in@evil.invalid/PressReleasePage.aspx?PRID=7">other</a>`
const article = `<div id="PrDateTime">Posted On: 29 OCT 2024 3:09PM by PIB Delhi</div>
<div id="pibReleaseBody"><p>New <b>policy</b></p><script>counter</script></div>`

func TestConditionalReplacement(t *testing.T) {
	round := 0
	requests := 0
	tr := transport(func(r *http.Request) (*http.Response, error) {
		requests++
		if round > 0 && (r.Header.Get("If-None-Match") != `"v1"` || r.Header.Get("If-Modified-Since") != "Tue, 29 Oct 2024 10:00:00 GMT") {
			t.Fatal("missing validators")
		}
		var body string
		switch r.URL.String() {
		case listing:
			if round > 0 {
				return response(304, ""), nil
			}
			body = links
		case release("123"):
			switch round {
			case 0:
				body = article
			case 1:
				return response(304, ""), nil
			case 2:
				body = article + "<footer>today</footer>"
			case 3:
				body = strings.Replace(article, "New", "Revised", 1)
			}
		default:
			t.Fatalf("unexpected request %v", r.URL)
		}
		res := response(200, body)
		res.Header.Set("ETag", `"v1"`)
		res.Header.Set("Last-Modified", "Tue, 29 Oct 2024 10:00:00 GMT")
		return res, nil
	})
	m := open(t, t.TempDir(), tr, nil)
	for ; round < 4; round++ {
		refresh(t, m, []int{1, 0, 0, 1}[round])
	}
	history, err := m.History(t.Context())
	if err != nil || len(history) != 3 || requests != 8 {
		t.Fatalf("history %v requests %d err %v", history, requests, err)
	}
	if history[0].Text != "New policy" || history[0].Mode != Live || !history[0].PublishedAt.Equal(launch) || history[1].Status != "duplicate" || history[2].Text != "Revised policy" {
		t.Fatalf("%+v", history)
	}
	for _, d := range history {
		raw, err := m.archive.Read(d.SHA256)
		if err != nil || !strings.Contains(string(raw), "pibReleaseBody") {
			t.Fatal("lost article", err)
		}
	}
}
func TestReview(t *testing.T) {
	for _, id := range []string{"listing", "123"} {
		m := open(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
			if id != "listing" && r.URL.String() == listing {
				return response(200, links), nil
			}
			return response(200, "<html><broken"), nil
		}), nil)
		d := refresh(t, m, 1)[0]
		if d.Status != Review || d.ID != id || d.Text != "" {
			t.Fatalf("%+v", d)
		}
		refresh(t, m, 0)
	}
}
func TestUnavailableAndRedirect(t *testing.T) {
	for _, status := range []int{302, 503, 304} {
		m := open(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() != listing {
				t.Fatal("followed redirect")
			}
			res := response(status, "")
			res.Header.Set("Location", "https://evil.invalid/")
			return res, nil
		}), nil)
		if docs, err := m.Refresh(t.Context()); err == nil || len(docs) != 0 {
			t.Fatalf("accepted %d", status)
		}
	}
}
func TestCancelPoll(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	m := open(t, t.TempDir(), transport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	}), nil)
	err := m.Poll(ctx, time.Hour, func([]Document, error) { t.Fatal("callback after cancellation") })
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestInvalidReplayExcerptNeedsReview(t *testing.T) {
	clock := func() time.Time { return launch }
	m := open(t, t.TempDir(), PMJAYReplay([]byte("corrupt capture"), clock), clock)
	if d := refresh(t, m, 1)[0]; d.Status != Review {
		t.Fatalf("%+v", d)
	}
}
