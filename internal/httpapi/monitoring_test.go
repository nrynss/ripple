package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/monitor"
)

// Fake sites need no pacing. TestSingleReadsArePaced in the monitor covers it.
func init() { liveLimits.Single = 0 }

// pib stands in for the official site with one release.
type pib struct{ calls atomic.Int32 }

func (p *pib) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls.Add(1)
	body := `<a href="/PressReleasePage.aspx?PRID=123">x</a>`
	if r.URL.Path != "/allRel.aspx" {
		body = `<div id="PrDateTime">Posted On: 13 DEC 2026 9:30AM by PIB Delhi</div><div id="pibReleaseBody">Official text</div>`
	}
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func inbox(t *testing.T, s *httptest.Server) sourceView {
	t.Helper()
	var v sourceView
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/monitor", "", "", 200)), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestScheduledCheckSharesLimit(t *testing.T) {
	dir, net := t.TempDir(), &pib{}
	a, err := openMode(t, dir, ModeLive, Live{Transport: net, PollEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	var v sourceView
	for range 100 {
		if v = inbox(t, s); v.LastCheck != nil && v.LastCheck.Outcome != monitor.Running {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if v.Mode != ModeLive || v.EverySeconds != 3600 || v.LastCheck == nil || v.LastCheck.Outcome != monitor.OK || v.LastCheck.Listed != 1 ||
		len(v.Documents) != 1 || v.Documents[0].ID != "123" || v.Documents[0].Excerpt != "Official text" {
		t.Fatalf("%+v", v)
	}
	// The schedule, the inbox and assistants share one limit.
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 429)
	if _, err := a.assistantCheck(t.Context(), a.active()); err == nil || !strings.Contains(err.Error(), "again yet") {
		t.Fatal(err)
	}
	if net.calls.Load() != 2 {
		t.Fatal("limited check reached the source", net.calls.Load())
	}
	a.Close()
	a, err = openMode(t, dir, ModeLive, Live{Transport: net, PollEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	restarted := httptest.NewServer(a.Handler())
	defer restarted.Close()
	request(t, restarted, "alice", "POST", "/api/monitor", "check", "", 429)
	if v := inbox(t, restarted); len(v.Documents) != 1 || net.calls.Load() != 2 {
		t.Fatalf("restart repeated work: %+v after %d calls", v, net.calls.Load())
	}
}

func TestCloseStopsACheck(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: hanging{}, PollEvery: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	for range 100 {
		if c, err := a.monitor.LastCheck(t.Context()); err != nil {
			t.Fatal(err)
		} else if c != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	started := time.Now()
	a.Close()
	if took := time.Since(started); took > 5*time.Second {
		t.Fatal("shutdown waited for the source", took)
	}
	if c, err := a.monitor.LastCheck(t.Context()); err != nil || c == nil || c.Outcome != monitor.Interrupted {
		t.Fatal(c, err)
	}
}

func TestReplayRefusesASchedule(t *testing.T) {
	if _, err := openMode(t, t.TempDir(), ModeReplay, Live{PollEvery: time.Hour}); err == nil {
		t.Fatal("replay accepted a polling schedule")
	}
}

// A check that never ran must not pass off an earlier partial result as its own.
func TestFailedCheckReturnsNoOldResult(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &pib{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Writer().Exec(`INSERT INTO monitor_checks VALUES('Live','2026-12-13T00:00:00Z','2026-12-13T00:00:01Z','2026-12-13T00:00:01Z','partial',2,1,1,0)`); err != nil {
		t.Fatal(err)
	}
	a.watch.stop()
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 503)
}

type refusing struct{ calls atomic.Int32 }

func (r *refusing) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls.Add(1)
	return &http.Response{StatusCode: 429, Header: http.Header{}, Body: http.NoBody}, nil
}

func TestReviewerIsToldToWait(t *testing.T) {
	site := &refusing{}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: site, OpenCodeAPIKey: "model-test"})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	for _, key := range []string{"one", "two"} {
		request(t, s, "alice", "POST", "/api/amendments", key, ask, 202)
		if e := settled(t, s); !strings.Contains(e.Reason, "asked for fewer requests") {
			t.Fatalf("%+v", e)
		}
	}
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 429)
	if site.calls.Load() != 1 {
		t.Fatal("sent a request during the back-off", site.calls.Load())
	}
}
