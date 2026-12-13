package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/discovery"
)

func TestVerifyOnlyExplicitArchivedRelease(t *testing.T) {
	site := &pib{}
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: site})
	if err != nil {
		t.Fatal(err)
	}
	started, finish := make(chan struct{}), make(chan struct{})
	a.verification.check = func(ctx context.Context, url, text string) discovery.Result {
		if url != "https://www.pib.gov.in/PressReleasePage.aspx?PRID=123&lang=1&reg=3" || text != "Official text" {
			t.Error("expected archived release")
		}
		close(started)
		select {
		case <-finish:
		case <-ctx.Done():
			t.Error("cancelled")
		}
		return discovery.Result{Selected: &discovery.Selection{Provider: discovery.Provider{Handle: "approved"}}, MatchedWords: 2}
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)
	doc := inbox(t, s).Documents[0]
	path := "/api/monitor/123/" + doc.SHA256 + "/verify"
	request(t, s, "", "POST", path, "one", "", 401)
	request(t, s, "alice", "POST", path, "", "", 400)
	request(t, s, "alice", "POST", path, "one", "https://untrusted.invalid", 400)
	request(t, s, "alice", "POST", path+"?url=anything", "one", "", 400)
	// The scheme guard consumes ?scheme=: another scheme is stale (409),
	// the active scheme with any further parameter is still refused (400),
	// and the active scheme alone passes both checks (the successful call
	// below carries it).
	request(t, s, "alice", "POST", path+"?scheme=ireland", "one", "", 409)
	request(t, s, "alice", "POST", path+"?scheme=pmjay&foo=bar", "one", "", 400)
	request(t, s, "alice", "POST", strings.Replace(path, "/123/", "/321/", 1), "one", "", 404)
	request(t, s, "alice", "POST", strings.Replace(path, doc.SHA256, "missing", 1), "one", "", 404)

	// Another click cannot trigger another fetch, even with a new request key.
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		r := httptest.NewRequest("POST", path+"?scheme=pmjay", nil)
		r.SetBasicAuth("alice", password)
		r.Header.Set("Idempotency-Key", "one")
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, r)
		done <- w
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("verification did not start")
	}
	request(t, s, "alice", "POST", path, "two", "", 429)
	close(finish)
	w := <-done
	var view verificationView
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.Provider != "approved" || view.MatchedWords != 2 || view.SHA256 != doc.SHA256 || view.ID != "123" || view.Fallback != "" {
		t.Fatal(w.Code, w.Body)
	}
	request(t, s, "alice", "POST", path, "three", "", 429)
	if calls := site.calls.Load(); calls != 2 {
		t.Fatalf("expected only the listing and release reads, got %d requests", calls)
	}
	// Decoding the same +05:30 timestamp twice outside India can allocate
	// distinct fixed zones. Compare instants rather than location pointers.
	after := inbox(t, s).Documents[0]
	if after.ID != doc.ID || after.URL != doc.URL || after.SHA256 != doc.SHA256 ||
		after.Status != doc.Status || after.Excerpt != doc.Excerpt ||
		!after.PublishedAt.Equal(doc.PublishedAt) || !after.DiscoveredAt.Equal(doc.DiscoveredAt) {
		t.Fatalf("verification changed the official source: before %+v, after %+v", doc, after)
	}

	_, replay, closeReplay := workspace(t, t.TempDir())
	defer closeReplay()
	request(t, replay, "alice", "POST", path, "one", "", 404)
}

func TestVerificationRefusesChangedArchiveAndLabelsFallback(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &pib{}})
	if err != nil {
		t.Fatal(err)
	}
	a.verification.check = func(context.Context, string, string) discovery.Result {
		return discovery.Result{
			Selected: &discovery.Selection{Provider: discovery.Provider{Handle: "approved"}},
			Attempts: []discovery.Attempt{{Reason: "selected"}, {Reason: "tool call failed"}},
			Fallback: discovery.DirectRetrieval,
		}
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)
	d := inbox(t, s).Documents[0]
	path := "/api/monitor/123/" + d.SHA256 + "/verify"
	if _, err := a.db.Writer().Exec("UPDATE monitored_documents SET passage='Altered text'"); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", path, "check", "", 409)
	if _, err := a.db.Writer().Exec("UPDATE monitored_documents SET passage=?", d.Excerpt); err != nil {
		t.Fatal(err)
	}
	raw := request(t, s, "alice", "POST", path, "again", "", 200)
	var view verificationView
	if json.Unmarshal([]byte(raw), &view) != nil || view.Fallback != discovery.DirectRetrieval || view.Reason != "tool call failed" || view.MatchedWords != 0 {
		t.Fatal(raw)
	}
}
