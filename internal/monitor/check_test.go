package monitor

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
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
	readable = false
	refresh(t, m, 1)
	docs, err := m.Recent(t.Context(), 2)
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
