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

type Report struct {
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
	tests, cases, err := readData(inputs)
	if err != nil {
		return Report{}, err
	}
	r := Report{Status: Fail, Validation: Fail, Tests: Skipped, EvaluationDate: tests.EvaluationDate, InputSHA256: map[string]string{}}
	for name, data := range inputs {
		r.InputSHA256[name] = fmt.Sprintf("%x", sha256.Sum256(data))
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
		if _, err := policy.Evaluate(p, nil, r.EvaluationDate); err != nil {
			return r.reject(err.Error())
		}
	}
	// Bound retained traces before evaluating any large caseload.
	if (nodes(old.Expression)+nodes(candidate.Expression))*len(cases) > 20000 {
		return r.reject("comparison exceeds trace budget")
	}
	r.Validation = Pass
	r.Tests = Fail
	witness, err := policy.CheckSeniorExpansion(old, candidate, r.EvaluationDate, 20241029)
	if err != nil {
		return r.reject(err.Error())
	}
	if witness != nil {
		r.Counterexample = witness
		return r.reject("senior expansion failed to preserve prior coverage")
	}
	for i, test := range tests.Checks {
		before, err := policy.Evaluate(old, test.facts(), r.EvaluationDate)
		if err != nil {
			return r.reject(err.Error())
		}
		after, err := policy.Evaluate(candidate, test.facts(), r.EvaluationDate)
		if err != nil {
			return r.reject(err.Error())
		}
		if before.Verdict != test.Old || after.Verdict != test.New {
			return r.reject(fmt.Sprintf("check %d expected %s/%s, got %s/%s", i, test.Old, test.New, before.Verdict, after.Verdict))
		}
	}
	r.Tests = Pass
	comparison, err := policy.Compare(old, candidate, cases, r.EvaluationDate)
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
