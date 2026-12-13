package evalrun

import (
	"crypto/sha256"
	"fmt"

	"github.com/nrynss/ripple/internal/policy"
)

const (
	Pass    = "pass"
	Fail    = "fail"
	Skipped = "skipped"
)

// Report names the scheme, and InputSHA256 covers its manifest and test suite.
type Report struct {
	Scheme         string                 `json:"scheme"`
	SchemeVersion  string                 `json:"scheme_version"`
	Status         string                 `json:"status"`
	Validation     string                 `json:"validation"`
	Tests          string                 `json:"tests"`
	EvaluationDate string                 `json:"evaluation_date"`
	InputSHA256    map[string]string      `json:"input_sha256"`
	Reason         string                 `json:"reason,omitempty"`
	Counterexample *policy.Counterexample `json:"counterexample,omitempty"`
	Comparison     *policy.Comparison     `json:"comparison,omitempty"`
}

func (r Report) reject(reason string) (Report, error) {
	r.Reason = reason
	return r, nil
}

// Run returns an error only for invalid transport. A completed rejection is
// a normal result so Keel can still collect the report after a zero exit.
func Run(inputs Inputs) (Report, error) {
	d, err := readData(inputs)
	if err != nil {
		return Report{}, err
	}
	r := Report{Scheme: d.scheme.ID, SchemeVersion: d.scheme.Version, Status: Fail, Validation: Fail, Tests: Skipped, EvaluationDate: d.date, InputSHA256: map[string]string{}}
	for name, data := range inputs {
		r.InputSHA256[name] = fmt.Sprintf("%x", sha256.Sum256(data))
	}
	if r.InputSHA256[TestsFile] != d.scheme.SuiteSHA256 {
		return r.reject("the tests are not the reviewed suite of this scheme")
	}
	old, err := policy.Parse(inputs[OldPolicyFile])
	if err != nil {
		return r.reject("old policy: " + err.Error())
	}
	candidate, err := policy.Parse(inputs[NewPolicyFile])
	if err != nil {
		return r.reject("new policy: " + err.Error())
	}
	for _, p := range []policy.Policy{old, candidate} {
		if !d.scheme.accepts(p) {
			return r.reject("policy fields differ from the scheme")
		}
		if _, err := policy.Evaluate(p, nil, r.EvaluationDate); err != nil {
			return r.reject(err.Error())
		}
	}
	// Bound retained traces before evaluating any large caseload.
	if (nodes(old.Expression)+nodes(candidate.Expression))*len(d.cases) > 20000 {
		return r.reject("comparison exceeds trace budget")
	}
	r.Validation = Pass
	r.Tests = Fail
	for _, rule := range d.scheme.Invariants {
		witness, err := policy.CheckPreserved(old, candidate, rule.Given, r.EvaluationDate, rule.Seed)
		if err != nil {
			return r.reject(err.Error())
		}
		if witness != nil {
			r.Counterexample = witness
			return r.reject("the amendment does not preserve earlier coverage")
		}
	}
	for i, test := range d.checks {
		before, err := policy.Evaluate(old, test.Facts, r.EvaluationDate)
		if err != nil {
			return r.reject(err.Error())
		}
		after, err := policy.Evaluate(candidate, test.Facts, r.EvaluationDate)
		if err != nil {
			return r.reject(err.Error())
		}
		if before.Verdict != test.Old || after.Verdict != test.New {
			return r.reject(fmt.Sprintf("check %d expected %s/%s, got %s/%s", i, test.Old, test.New, before.Verdict, after.Verdict))
		}
	}
	r.Tests = Pass
	comparison, err := policy.Compare(old, candidate, d.cases, r.EvaluationDate)
	if err != nil {
		return r.reject(err.Error())
	}
	for i, row := range comparison.Changes {
		if row.Old.Verdict == policy.Eligible && row.New.Verdict != policy.Eligible {
			r.Tests = Fail
			return r.reject(fmt.Sprintf("comparison lost prior coverage at index %d", i))
		}
	}
	r.Comparison = &comparison
	r.Status = Pass
	return r, nil
}

func nodes(e policy.Expr) int {
	n := 1
	for _, c := range e.Children {
		n += nodes(c)
	}
	return n
}
