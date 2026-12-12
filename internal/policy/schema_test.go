package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func ruleFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../testdata/rules/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundTrip(t *testing.T) {
	for _, name := range []string{"old-policy", "new-policy"} {
		p, err := Parse(ruleFixture(t, name))
		if err != nil {
			t.Fatal(err)
		}
		first, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var q Policy
		if err := json.Unmarshal(first, &q); err != nil {
			t.Fatal(err)
		}
		second, err := json.Marshal(q)
		if err != nil || !bytes.Equal(first, second) {
			t.Fatalf("unstable %s: %v", name, err)
		}
	}
}

func reject(t *testing.T, data []byte, path string) {
	t.Helper()
	_, err := Parse(data)
	var v *ValidationError
	if !errors.As(err, &v) || v.Path != path {
		t.Fatalf("expected rejection at %s, got %v", path, err)
	}
}

func TestInvalidFixtures(t *testing.T) {
	reject(t, ruleFixture(t, "invalid/malformed-children"), "$.expression.children")
	reject(t, ruleFixture(t, "invalid/broken-reference"), "$.expression.clause_id")
	reject(t, ruleFixture(t, "invalid/invalid-date"), "$.expression.value")
}

func TestClosedSchema(t *testing.T) {
	valid := string(ruleFixture(t, "new-policy"))
	for _, tc := range []struct{ from, to, path string }{
		{`"op": "any"`, `"Op":"any"`, "$.expression.Op"},
		{`"op": "any"`, `"op":"all","o\u0070":"any"`, "$.expression.op"},
		{`"op": "any"`, `"op":"any","field":null`, "$.expression.field"},
		{`"op": "any"`, `"op":"any","value":false`, "$.expression"},
		{`"op": "any"`, `"op":"any","script":"run()"`, "$.expression.script"},
		{`"gte"`, `"eval"`, "$.expression.children[1].op"},
		{`"age_on_date"`, `"age"`, "$.expression.children[1].field"},
		{`"date_of_birth": "date"`, `"date_of_birth":"integer"`, "$.fields.date_of_birth"},
		{`"value": 70`, `"value":70.5`, "$.expression.children[1].value"},
		{`"value": 70`, `"value":"70"`, "$.expression.children[1].value"},
		{`"value": 70`, `"value":9223372036854775808`, "$.expression.children[1].value"},
		{`"value": 70`, `"value":null`, "$.expression.children[1].value"},
		{`"value": 70`, `"value":70,"children":[]`, "$.expression.children[1].children"},
		{`"value": true`, `"value":1`, "$.expression.children[0].value"},
		{`"2024-10-29"`, `"2024-10-29","effective_until":"2024-10-29"`, "$.effective_until"},
		{`"source_sha256": "`, `"source_sha256":"g`, "$.evidence.baseline.source_sha256"},
		{`"passage": "`, `"passage":" ","location2":"`, "$.evidence.baseline.location2"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			reject(t, []byte(strings.Replace(valid, tc.from, tc.to, 1)), tc.path)
		})
	}
	reject(t, []byte(valid+"{}"), "$")
}

func TestOperators(t *testing.T) {
	p, err := Parse(ruleFixture(t, "old-policy"))
	if err != nil {
		t.Fatal(err)
	}
	p.Fields["district"] = "string"
	p.Expression = Expr{Op: "all", Children: []Expr{
		{Op: "in", Field: "district", Value: []any{"a", "b"}, ClauseID: "baseline"},
		{Op: "lt", Field: "date_of_birth", Value: "2000-02-29", ClauseID: "baseline"},
		{Op: "not", Children: []Expr{{Op: "present", Field: "date_of_birth", ClauseID: "baseline"}}},
	}}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Parse(data); err != nil {
		t.Fatal(err)
	}
	p.Expression.Children[0].Value = []any{"a", false}
	data, _ = json.Marshal(p)
	reject(t, data, "$.expression.children[0].value[1]")
}

func TestExpressionDepth(t *testing.T) {
	p, err := Parse(ruleFixture(t, "old-policy"))
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= MaxDepth; i++ {
		p.Expression = Expr{Op: "not", Children: []Expr{p.Expression}}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if i == MaxDepth {
			reject(t, data, "$.expression"+strings.Repeat(".children[0]", MaxDepth))
		} else if _, err := Parse(data); err != nil {
			t.Fatal(err)
		}
	}
}

func FuzzPolicy(f *testing.F) {
	b, err := os.ReadFile("../../testdata/rules/new-policy.json")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b)
	f.Add([]byte(`{"expression":{"children":[null]}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		p, err := Parse(data)
		if err != nil {
			return
		}
		wire, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(wire); err != nil {
			t.Fatal(err)
		}
	})
}
