package httpapi

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

func ireland(t *testing.T) scheme.Scheme {
	t.Helper()
	r, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(scheme.Ireland)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// Opening a replay workspace for Ireland runs the shared replay path: the
// pinned release is drafted by the reviewed-rule replay, proposed and made
// reviewable. The drafted candidate must be the scheme's baseline and
// reviewed amendment, byte for byte underneath the canonical encoding.
func TestIrishReplayWorkspace(t *testing.T) {
	dir := t.TempDir()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	selected := ireland(t)
	a, err := Open(t.Context(), Config{
		Scheme: selected, DB: db, History: h, Directory: filepath.Join(dir, "docs"),
		Tenant: "tenant", Reviewers: map[string]string{"alice": password},
		Evaluator: []byte("offline-fixture"), Mode: ModeReplay,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()

	docs, err := a.monitor.Recent(t.Context(), 10)
	if err != nil {
		t.Fatal(err)
	}
	recording, err := selected.Recording()
	if err != nil {
		t.Fatal(err)
	}
	const slug = "minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7"
	if len(docs) != 1 || docs[0].ID != slug || docs[0].Status != monitor.Pending || docs[0].SHA256 != documents.Digest(recording.Source) {
		t.Fatalf("Irish replay documents %+v", docs)
	}

	candidate := a.current()
	if candidate.Scheme != scheme.Ireland {
		t.Fatalf("candidate scheme %q", candidate.Scheme)
	}
	oldPolicy, err := policy.Parse(candidate.OldPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(oldPolicy, selected.Baseline) {
		t.Fatalf("candidate baseline %+v, want %+v", oldPolicy, selected.Baseline)
	}
	reviewed, err := policy.Parse(recording.Rule)
	if err != nil {
		t.Fatal(err)
	}
	newPolicy, err := policy.Parse(candidate.NewPolicy)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(newPolicy, reviewed) {
		t.Fatalf("candidate amendment %+v, want %+v", newPolicy, reviewed)
	}
}
