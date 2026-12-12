package history

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/policy"
)

func historyFixture(t *testing.T) (policy.Policy, policy.Policy, []byte) {
	t.Helper()
	read := func(path string) []byte {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	parse := func(path string) policy.Policy {
		p, err := policy.Parse(read(path))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	return parse("../../testdata/rules/old-policy.json"), parse("../../testdata/rules/new-policy.json"), read("../evalrun/testdata/tests.json")
}

func TestCandidateLifecycle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "policy.doltlite")
	s, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old, next, tests := historyFixture(t)
	s.Trust("pmjay", documents.Digest(tests))
	base, err := s.Seed(ctx, "pmjay", old)
	if err != nil {
		t.Fatal(err)
	}
	if again, err := s.Seed(ctx, "pmjay", old); err != nil || again != base {
		t.Fatalf("duplicate seed: %s %v", again, err)
	}
	source := next.Evidence["expansion"].SourceSHA256
	c, err := s.Propose(ctx, "pmjay", base, source, next, tests)
	if err != nil {
		t.Fatal(err)
	}
	if c.BaseCommit != base || c.CandidateCommit == base || c.CandidateCommit == "" || c.Branch != "candidate/pmjay/2024-10-29-"+source || !bytes.Equal(c.Tests, tests) {
		t.Fatal("incorrect proposal identity or fixture")
	}
	if len(c.Changes) != 1 || c.Changes[0].Kind != "added" || c.Changes[0].ClauseID != "expansion" || c.Changes[0].Old != nil || c.Changes[0].New.Evidence != next.Evidence["expansion"] {
		t.Fatalf("bad addition: %+v", c.Changes)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Propose(ctx, "pmjay", base, source, next, tests); err == nil {
		t.Fatal("proposed without a trusted suite")
	}
	s.Trust("pmjay", documents.Digest(tests))
	if again, err := s.Propose(ctx, "pmjay", base, source, next, tests); err != nil || !reflect.DeepEqual(again, c) {
		t.Fatalf("repeated ingestion after reopen: %v", err)
	}
	if _, err := s.Candidate(ctx, "candidate/other/2024-10-29-"+source); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing branch: %v", err)
	}
	if err := s.onMain(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SELECT dolt_checkout(?)", c.Branch); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, "SELECT dolt_checkout('missing')")
		return err
	}); err == nil {
		t.Fatal("missing checkout succeeded")
	}
	approved, fixtures, err := s.Approved(ctx, "pmjay")
	if err != nil || !bytes.Equal(approved, c.OldPolicy) || string(fixtures) != "[]" {
		t.Fatal("candidate leaked into approved snapshot", err)
	}

	next.Expression.Children[1].Value = json.Number("71")
	if _, err := s.Propose(ctx, "pmjay", base, source, next, tests); !errors.Is(err, ErrCandidateConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
	if err := s.onMain(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "SELECT dolt_merge(?)", c.Branch)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if after, err := s.Candidate(ctx, c.Branch); err != nil || !reflect.DeepEqual(after, c) {
		t.Fatalf("review changed after merge: %v", err)
	}
	next.EffectiveFrom = "2025-01-01"
	if _, err := s.Propose(ctx, "pmjay", base, source, next, tests); !errors.Is(err, ErrStaleBase) {
		t.Fatalf("stale base: %v", err)
	}
	changed, err := s.Propose(ctx, "pmjay", c.CandidateCommit, source, next, tests)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed.Changes) != 1 || changed.StructureChanged {
		t.Fatal("expected threshold edit only")
	}
	d := changed.Changes[0]
	if d.Kind != "changed" || d.ClauseID != "expansion" || d.Old.Predicates[0].Value != json.Number("70") || d.New.Predicates[0].Value != json.Number("71") {
		t.Fatalf("bad threshold diff: %+v", d)
	}
}

func TestCandidateRejectsUntrustedInputs(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old, next, tests := historyFixture(t)
	s.Trust("pmjay", documents.Digest(tests))
	base, err := s.Seed(ctx, "pmjay", old)
	if err != nil {
		t.Fatal(err)
	}
	source := next.Evidence["expansion"].SourceSHA256
	for _, bad := range [][]byte{nil, bytes.Replace(tests, []byte("true"), []byte("false"), 1), bytes.Replace(tests, []byte("SYN-001"), []byte("household-id"), 1)} {
		if _, err := s.Propose(ctx, "pmjay", base, source, next, bad); err == nil {
			t.Fatal("accepted untrusted fixtures")
		}
	}
	if _, err := s.Propose(ctx, "pmjay", base, old.Evidence["baseline"].SourceSHA256, next, tests); err == nil {
		t.Fatal("accepted unrelated source")
	}
	if _, err := s.Seed(ctx, "pmjay", next); err == nil {
		t.Fatal("seed overwrote approved policy")
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM dolt_branches").Scan(&count); err != nil || count != 1 {
		t.Fatalf("unexpected branch count %d %v", count, err)
	}
}

func TestLogicAndEvidenceDiff(t *testing.T) {
	_, old, _ := historyFixture(t)
	_, next, _ := historyFixture(t)
	next.Expression.Op = "all"
	if changes, structure := diff(old, next); !structure || len(changes) != 0 {
		t.Fatal("lost logic-only edit")
	}
	entry := next.Evidence["expansion"]
	entry.Location = "new paragraph"
	next.Evidence["expansion"] = entry
	if changes, _ := diff(old, next); len(changes) != 1 || changes[0].Old.Evidence.Location == changes[0].New.Evidence.Location {
		t.Fatal("lost evidence edit")
	}
}
