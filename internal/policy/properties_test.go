package policy

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

func TestIndependentComparison(t *testing.T) {
	read := func(name string, out any) {
		t.Helper()
		b, err := os.ReadFile("../../testdata/cases/" + name + ".json")
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	var inputs []map[string]any
	var key []struct {
		ID       string
		Old, New Verdict
		Group    Group
	}
	read("cases", &inputs)
	read("answers", &key)
	cases := make([]Case, 0, len(inputs))
	for _, facts := range inputs {
		id := facts["id"].(string)
		delete(facts, "id")
		delete(facts, "synthetic")
		cases = append(cases, Case{id, facts})
	}
	old, new := readPolicy(t, "old-policy"), readPolicy(t, "new-policy")
	got, err := Compare(old, new, cases, launch)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Changes) != 200 || len(got.Changes) != len(key) || got.EvaluationDate != launch {
		t.Fatal("unexpected comparison coverage")
	}
	seen := map[string]bool{}
	for i, row := range got.Changes {
		want := key[i]
		if seen[row.ID] || row.ID != want.ID || row.Old.Verdict != want.Old || row.New.Verdict != want.New || row.Group != want.Group || len(row.Old.Trace) == 0 || len(row.New.Trace) == 0 {
			t.Fatalf("got %+v, want %+v", row, want)
		}
		seen[row.ID] = true
	}
	if !reflect.DeepEqual(got.Counts, map[Group]int{NewlyEligible: 50, LosingEligibility: 0, Unchanged: 149, Unclear: 1}) {
		t.Fatalf("unexpected counts %v", got.Counts)
	}
}

func TestAllTransitions(t *testing.T) {
	verdicts := []Verdict{Eligible, Ineligible, Unknown}
	want := [3][3]Group{{Unchanged, LosingEligibility, Unclear}, {NewlyEligible, Unchanged, Unclear}, {Unclear, Unclear, Unclear}}
	for i, a := range verdicts {
		for j, b := range verdicts {
			if g := Classify(a, b); g != want[i][j] {
				t.Errorf("%s to %s got %s", a, b, g)
			}
		}
	}
}

func TestComparisonAtomicity(t *testing.T) {
	old, new := readPolicy(t, "old-policy"), readPolicy(t, "new-policy")
	good := Case{ID: "ok"}
	for _, cases := range [][]Case{
		nil, {good, good}, {good, {ID: " "}}, {good, {ID: "bad", Facts: map[string]any{"previously_eligible": "yes"}}},
	} {
		if got, err := Compare(old, new, cases, launch); err == nil || !reflect.DeepEqual(got, Comparison{}) {
			t.Fatalf("expected failure without partial results, got %+v, %v", got, err)
		}
	}
}

func TestPreservedCoverage(t *testing.T) {
	old, new := readPolicy(t, "old-policy"), readPolicy(t, "new-policy")
	const seed = 20241029
	covered := map[string]any{"previously_eligible": true}
	if witness, err := CheckPreserved(old, new, covered, launch, seed); err != nil || witness != nil {
		t.Fatalf("unexpected witness %+v, %v", witness, err)
	}
	// A conjunction incorrectly requires even covered households to prove age.
	new.Expression.Op = "all"
	witness, err := CheckPreserved(old, new, covered, launch, seed)
	if err != nil || !reflect.DeepEqual(witness, &Counterexample{Facts: covered, Old: Eligible, New: Unknown}) {
		t.Fatalf("expected minimal witness, got %+v, %v", witness, err)
	}
	// Let missing birthdays pass but drop known younger beneficiaries. Only
	// generated facts can expose this error after the minimal example passes.
	new.Expression = Expr{Op: "any", Children: []Expr{new.Expression, {Op: "not", Children: []Expr{{Op: "present", Field: "date_of_birth", ClauseID: "expansion"}}}}}
	first, err := CheckPreserved(old, new, covered, launch, seed)
	if err != nil || first == nil || first.New != Ineligible || first.Facts["date_of_birth"].(string) <= "1954-10-29" {
		t.Fatalf("expected younger witness, got %+v, %v", first, err)
	}
	second, err := CheckPreserved(old, new, covered, launch, seed)
	if err != nil || !reflect.DeepEqual(first, second) {
		t.Fatalf("unrepeatable witness %+v, %v", second, err)
	}
}
