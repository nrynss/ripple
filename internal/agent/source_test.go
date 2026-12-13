package agent_test

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// PM-JAY instructions carry the PIB source, so they must refuse an Irish
// monitor's release at the source stage without drafting. This lives in
// agent_test because scheme imports agent.
func TestCrossSchemeInstructionsRefused(t *testing.T) {
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := registry.Get(scheme.PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	instructions := s.Instructions()
	if instructions.Source != monitor.PIB {
		t.Fatalf("PM-JAY instructions source %v", instructions.Source)
	}
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	excerpt, err := os.ReadFile("../../testdata/policy/ireland/doh-release-2023.txt")
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Date(2023, 8, 12, 9, 0, 0, 0, time.UTC) }
	archive := filepath.Join(dir, "documents")
	m, err := monitor.New(t.Context(), monitor.Config{DB: db, Directory: archive, Transport: monitor.IrishReplay(excerpt, clock), Clock: clock, Replay: true, Source: monitor.Irish})
	if err != nil {
		t.Fatal(err)
	}
	if m.Source() != monitor.Irish {
		t.Fatalf("monitor source %v", m.Source())
	}
	docs, err := m.Refresh(t.Context())
	if err != nil || len(docs) != 1 || docs[0].Status != monitor.Pending {
		t.Fatalf("Irish replay: %+v %v", docs, err)
	}
	c := agent.Client{
		Instructions:    instructions,
		LiveUseVerified: true,
		APIKey:          "replay",
		Archive:         documents.Archive(archive),
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("drafted from cross-scheme evidence")
			return nil, nil
		}),
	}
	if got := c.Extract(t.Context(), m, docs[0].SHA256, ""); got.Status != agent.NeedsReview || got.Stage != "source" {
		t.Fatalf("cross-scheme extract %+v", got)
	}
}
