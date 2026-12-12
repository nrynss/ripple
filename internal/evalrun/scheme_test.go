package evalrun

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/nrynss/ripple/internal/policy"
)

// second is a fictional ferry discount. It uses other facts and another
// threshold than PM-JAY, has no date of birth, and needs no change here.
func second() Inputs {
	rule := func(version, expression, extra string) []byte {
		return []byte(`{"version":"` + version + `","effective_from":"2030-01-01","fields":{"pass_holder":"boolean","crossings":"integer"},
 "evidence":{"baseline":{"passage":"Pass holders travel free.","source_sha256":"` + strings.Repeat("a", 64) + `","location":"fiction"}` + extra + `},"expression":` + expression + `}`)
	}
	const held = `{"op":"eq","field":"pass_holder","value":true,"clause_id":"baseline"}`
	in := Inputs{
		OldPolicyFile: rule("old", held, ""),
		NewPolicyFile: rule("new", `{"op":"any","children":[`+held+`,{"op":"gte","field":"crossings","value":12,"clause_id":"expansion"}]}`,
			`,"expansion":{"passage":"So do people with 12 crossings.","source_sha256":"`+strings.Repeat("b", 64)+`","location":"fiction"}`),
		TestsFile: []byte(`{"evaluation_date":"2030-01-01","checks":[
 {"id":"F-1","synthetic":true,"pass_holder":false,"crossings":11,"old":"ineligible","new":"ineligible"},
 {"id":"F-2","synthetic":true,"pass_holder":false,"crossings":12,"old":"ineligible","new":"eligible"},
 {"id":"F-3","synthetic":true,"pass_holder":true,"old":"eligible","new":"eligible"}]}`),
		CasesFile: []byte(`[{"id":"F-1","synthetic":true,"pass_holder":false,"crossings":40},
 {"id":"F-2","synthetic":true,"pass_holder":true,"crossings":0},{"id":"F-3","synthetic":true,"pass_holder":false,"crossings":null}]`),
	}
	in[SchemeFile] = []byte(`{"schema":1,"id":"ferry","version":"1","name":"Ferry discount","jurisdiction":"XX",
 "fields":{"pass_holder":{"type":"boolean","required":true},"crossings":{"type":"integer"}},
 "invariants":[{"kind":"preserves_coverage","given":{"pass_holder":true},"seed":1}],
 "suite_sha256":"` + fmt.Sprintf("%x", sha256.Sum256(in[TestsFile])) + `",
 "files":{"baseline":"b","tests":"t","cases":"c","evidence":["e"]},
 "outreach":{"language":"en","locales":{"en":"en.txt"}}}`)
	return in
}

func TestSecondScheme(t *testing.T) {
	r, err := Run(second())
	if err != nil || r.Status != Pass || r.Scheme != "ferry" {
		t.Fatalf("%+v %v", r, err)
	}
	want := map[policy.Group]int{policy.NewlyEligible: 1, policy.Unchanged: 1, policy.Unclear: 1, policy.LosingEligibility: 0}
	for group, n := range want {
		if r.Comparison.Counts[group] != n {
			t.Fatalf("counts %v", r.Comparison.Counts)
		}
	}
	// Ending free travel for pass holders breaks the scheme's own invariant.
	in := second()
	in[NewPolicyFile] = bytes.Replace(in[NewPolicyFile], []byte(`"any"`), []byte(`"all"`), 1)
	if r, err := Run(in); err != nil || r.Status != Fail || r.Counterexample == nil || r.Counterexample.Facts["pass_holder"] != true {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestSchemeMismatchIsRejected(t *testing.T) {
	// Each is a completed verdict that names the problem and compares nothing.
	for name, tc := range map[string]struct {
		change func(Inputs)
		reason string
	}{
		"another suite": {func(in Inputs) {
			in[TestsFile] = bytes.Replace(in[TestsFile], []byte(`"crossings":11`), []byte(`"crossings":10`), 1)
		}, "reviewed suite"},
		"undeclared field": {func(in Inputs) {
			in[NewPolicyFile] = bytes.Replace(in[NewPolicyFile], []byte(`"crossings":"integer"`), []byte(`"crossings":"integer","age":"integer"`), 1)
		}, "fields differ"},
	} {
		in := second()
		tc.change(in)
		if r, err := Run(in); err != nil || r.Status != Fail || r.Comparison != nil || !strings.Contains(r.Reason, tc.reason) {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
	// PM-JAY's suite and cases do not fit this scheme's fields at all.
	in, india := second(), fixture(t)
	in[CasesFile] = india[CasesFile]
	if _, err := Run(in); err == nil {
		t.Error("accepted another scheme's cases")
	}
}

func TestInvalidManifest(t *testing.T) {
	good := string(second()[SchemeFile])
	if _, err := ParseScheme([]byte(good)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range [][2]string{
		{`"schema":1`, `"schema":2`},
		{`"schema":1,`, ``},
		{`"schema":1`, `"schema":1,"schema":1`},
		{`"id":"ferry"`, `"id":""`},
		{`"id":"ferry",`, ``},
		{`"id":"ferry"`, `"id":"Ferry/../x"`},
		{`"version":"1"`, `"version":" "`},
		{`"version":"1"`, `"version":"1","script":"exit 0"`},
		{`"jurisdiction":"XX"`, `"jurisdiction":"x"`},
		{`"type":"integer"`, `"type":"expression"`},
		{`"crossings":{`, `"age_on_date":{`},
		{`"crossings":{`, `"date_of_birth":{`},
		{`"preserves_coverage"`, `"eval"`},
		{`{"pass_holder":true}`, `{"pass_holder":"true"}`},
		{`{"pass_holder":true}`, `{"unknown":true}`},
		{`{"pass_holder":true}`, `{}`},
		{`{"pass_holder":true}`, `{"pass_holder":{"op":"eq"}}`},
		{`"suite_sha256":"`, `"suite_sha256":"z`},
		{`"language":"en"`, `"language":"ml"`},
	} {
		bad := strings.Replace(good, tc[0], tc[1], 1)
		if bad == good {
			t.Fatalf("no change for %s", tc[0])
		}
		if _, err := ParseScheme([]byte(bad)); err == nil {
			t.Errorf("accepted %s", tc[1])
		}
	}
}
