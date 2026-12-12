package policy

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"testing"
)

const launch = "2024-10-29"

func readPolicy(t *testing.T, name string) Policy {
	t.Helper()
	p, err := Parse(ruleFixture(t, name))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func evaluate(t *testing.T, p Policy, facts map[string]any) Result {
	t.Helper()
	r, err := Evaluate(p, facts, launch)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTruthTables(t *testing.T) {
	p := readPolicy(t, "old-policy")
	p.Fields = map[string]string{"a": "boolean", "b": "boolean"}
	a := Expr{Op: "eq", Field: "a", Value: true, ClauseID: "baseline"}
	b := a
	b.Field = "b"
	inputs := []any{true, false, nil}
	for op, want := range map[string][3][3]Verdict{
		"all": {{Eligible, Ineligible, Unknown}, {Ineligible, Ineligible, Ineligible}, {Unknown, Ineligible, Unknown}},
		"any": {{Eligible, Eligible, Eligible}, {Eligible, Ineligible, Unknown}, {Eligible, Unknown, Unknown}},
	} {
		p.Expression = Expr{Op: op, Children: []Expr{a, b}}
		for i, x := range inputs {
			for j, y := range inputs {
				r := evaluate(t, p, map[string]any{"a": x, "b": y})
				if r.Verdict != want[i][j] || len(r.Trace) != 3 {
					t.Errorf("%v %s %v got %+v", x, op, y, r)
				}
			}
		}
	}
	p.Expression = Expr{Op: "not", Children: []Expr{a}}
	for i, want := range []Verdict{Ineligible, Eligible, Unknown} {
		r := evaluate(t, p, map[string]any{"a": inputs[i]})
		if r.Verdict != want || len(r.Trace) != 2 {
			t.Errorf("not %v got %+v", inputs[i], r)
		}
	}
}

func TestSeniorBoundaries(t *testing.T) {
	p := readPolicy(t, "new-policy")
	b, err := os.ReadFile("../../testdata/cases/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for i, want := range []Verdict{Ineligible, Eligible, Eligible, Eligible, Unknown, Eligible, Eligible, Eligible} {
		facts := cases[i]
		facts["age_on_date"] = 120 // derived age cannot be overridden
		r := evaluate(t, p, facts)
		if r.Verdict != want || !reflect.DeepEqual(r, evaluate(t, p, facts)) {
			t.Errorf("case %d got %+v", i+1, r)
		}
		if facts["date_of_birth"] == nil {
			if !slices.Equal(r.Missing, []string{"date_of_birth"}) || r.Trace[1].Outcome != Indeterminate || r.Trace[1].Reason != "missing date_of_birth" {
				t.Errorf("missing age got %+v", r)
			}
		} else if len(r.Missing) > 0 {
			t.Errorf("unexpected missing facts %+v", r)
		}
		if i == 2 && (!slices.Equal(r.Matched, []string{"expansion"}) || !slices.Equal(r.Failed, []string{"baseline"})) {
			t.Errorf("birthday trace %+v", r)
		}
	}
}

func TestPredicates(t *testing.T) {
	p := readPolicy(t, "old-policy")
	for _, tc := range []struct {
		typ, op      string
		value, input any
		want         Verdict
	}{
		{"integer", "eq", json.Number("9007199254740993"), int64(9007199254740993), Eligible},
		{"integer", "ne", json.Number("9007199254740993"), json.Number("9007199254740992"), Eligible},
		{"integer", "lt", 0, -1, Eligible},
		{"integer", "gt", 1, 1, Ineligible},
		{"date", "lte", "2024-01-01", "2024-01-01", Eligible},
		{"date", "gte", "2024-02-29", "2024-02-28", Ineligible},
		{"string", "in", []any{"a", "b"}, "b", Eligible},
		{"integer", "in", []any{json.Number("1"), 2}, int64(3), Ineligible},
		{"boolean", "present", nil, false, Eligible},
		{"boolean", "present", nil, nil, Ineligible},
		{"boolean", "eq", false, nil, Unknown},
	} {
		p.Fields = map[string]string{"x": tc.typ}
		p.Expression = Expr{Op: tc.op, Field: "x", ClauseID: "baseline", Value: tc.value}
		r := evaluate(t, p, map[string]any{"x": tc.input})
		if r.Verdict != tc.want {
			t.Errorf("case %+v got %+v", tc, r)
		}
	}
}

func TestEvaluationDates(t *testing.T) {
	if ageOn("2000-02-29", "2023-02-28") != 22 || ageOn("2000-02-29", "2023-03-01") != 23 {
		t.Fatal("leap birthday")
	}
	p := readPolicy(t, "new-policy")
	p.EffectiveUntil = "2024-11-01"
	for _, date := range []string{"", "2024-10-28", "2024-11-01", "2024-10-32"} {
		if _, err := Evaluate(p, nil, date); err == nil {
			t.Errorf("accepted %q", date)
		}
	}
	for _, dob := range []any{"1954-02-30", "2024-10-30", 1} {
		if _, err := Evaluate(p, map[string]any{"date_of_birth": dob}, launch); err == nil {
			t.Errorf("accepted %v", dob)
		}
	}
}
