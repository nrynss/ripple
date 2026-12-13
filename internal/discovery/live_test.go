package discovery_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/store"
	"golang.org/x/net/html"
)

// This separate opt-in sends only public URLs. RIPPLE_LIVE_DISCOVERY remains
// search-only. Neither test reads a workspace or requires provider credentials.
func TestLiveRetrieval(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_RETRIEVAL") != "1" {
		t.Skip("set RIPPLE_LIVE_RETRIEVAL=1 to invoke the anonymous retrieval adapter")
	}
	r := discovery.Resolver{}
	t.Log("UTC", time.Now().UTC().Format(time.RFC3339))
	t.Run("Translation", func(t *testing.T) {
		v := r.Resolve(t.Context(), discovery.Translate)
		t.Logf("translation %s %+v", v.Fallback, v.Attempts)
		if v.Selected != nil || v.Fallback != discovery.ManualTranslation || len(v.Attempts) == 0 || v.Attempts[0].Handle == "" {
			t.Fatal("expected a live search and manual queue")
		}
	})
	t.Run("Ireland", func(t *testing.T) {
		clause := officialClause(t)
		v := r.VerifyRelease(t.Context(), discovery.IrishOrderURL, clause)
		t.Logf("retrieval %+v provider=%+v", v, v.Selected)
		if v.Fallback != "" || v.Selected == nil || v.MatchSHA256 != documents.Digest([]byte(clause)) || v.MatchedWords != len(strings.Fields(clause)) {
			t.Fatal("could not corroborate all of Article 2")
		}
	})
	t.Run("PIB", func(t *testing.T) {
		dir := t.TempDir()
		db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		archive := filepath.Join(dir, "documents")
		m, err := monitor.New(t.Context(), monitor.Config{DB: db, Directory: archive})
		if err != nil {
			t.Fatal(err)
		}
		d, err := m.Release(t.Context(), "2069177")
		if err != nil {
			t.Fatal(err)
		}
		text, err := m.VerifiedPassage(d, documents.Archive(archive))
		if err != nil {
			t.Fatal(err)
		}
		v := r.VerifyRelease(t.Context(), d.URL, text)
		t.Logf("PIB %s official text SHA-256 %s retrieval %+v provider=%+v", d.ID, d.TextSHA256, v, v.Selected)
		if v.Fallback == discovery.DirectRetrieval {
			if v.MatchedWords != 0 || v.MatchSHA256 != "" {
				t.Fatal("unverified fallback advertised a match")
			}
		} else if v.Fallback != "" || v.Selected == nil || v.MatchedWords == 0 {
			t.Fatal("neither a verified match nor a direct fallback")
		}
	})
}

// Read the actual order independently before consulting Wellknown. Compare it
// with the archived source and locate the cited text in the official HTML.
func officialClause(t *testing.T) string {
	t.Helper()
	const base = "../../testdata/policy/ireland/"
	b, err := os.ReadFile(base + "evidence.json")
	if err != nil {
		t.Fatal(err)
	}
	var evidence struct {
		Versions []struct {
			Citations []struct{ Source, Location, Excerpt string }
		}
	}
	if err := json.Unmarshal(b, &evidence); err != nil {
		t.Fatal(err)
	}
	var clause string
	for _, version := range evidence.Versions {
		for _, c := range version.Citations {
			if c.Source == "si-2023-401" && c.Location == "Article 2" {
				clause = c.Excerpt
			}
		}
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(discovery.IrishOrderURL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != 200 || len(body) >= 1<<20 {
		t.Fatal("official order unavailable")
	}
	archived, err := os.ReadFile(base + "si-2023-401.html")
	if err != nil || !bytes.Equal(body, archived) {
		t.Fatal("review the changed official order before verifying the provider")
	}
	tree, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for n := range tree.Descendants() {
		if n.Type == html.TextNode && n.Parent.Data != "script" && n.Parent.Data != "style" {
			text.WriteString(n.Data)
		}
	}
	if clause == "" || !strings.Contains(strings.Join(strings.Fields(text.String()), " "), clause) {
		t.Fatal("Article 2 missing from official order")
	}
	t.Log("official SHA-256", documents.Digest(body))
	return clause
}
