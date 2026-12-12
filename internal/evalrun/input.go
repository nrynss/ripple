// Package evalrun is the shared contract between Ripple and the offline evaluator.
package evalrun

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nrynss/ripple/internal/policy"
)

const (
	OldPolicyFile = "old-policy.json"
	NewPolicyFile = "new-policy.json"
	TestsFile     = "tests.json"
	CasesFile     = "cases.json"
	ResultsFile   = "results.json"
	MaxBytes      = 8 << 20
)

// InputNames returns the complete set in validation order.
func InputNames() []string { return []string{OldPolicyFile, NewPolicyFile, TestsFile, CasesFile} }

type Inputs map[string][]byte

type record struct {
	ID                 string  `json:"id"`
	Synthetic          bool    `json:"synthetic"`
	PreviouslyEligible *bool   `json:"previously_eligible"`
	DateOfBirth        *string `json:"date_of_birth"`
}

type check struct {
	record
	Old policy.Verdict `json:"old"`
	New policy.Verdict `json:"new"`
}

type suite struct {
	EvaluationDate string  `json:"evaluation_date"`
	Checks         []check `json:"checks"`
}

func (r record) facts() map[string]any {
	facts := map[string]any{"previously_eligible": *r.PreviouslyEligible}
	if r.DateOfBirth != nil {
		facts["date_of_birth"] = *r.DateOfBirth
	}
	return facts
}

func validDate(s string) bool {
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Year() > 0
}

func (r record) valid(on string, seen map[string]bool) bool {
	if r.ID != strings.TrimSpace(r.ID) || r.ID == "" || len(r.ID) > 128 || seen[r.ID] || !r.Synthetic || r.PreviouslyEligible == nil {
		return false
	}
	seen[r.ID] = true
	return r.DateOfBirth == nil || validDate(*r.DateOfBirth) && *r.DateOfBirth <= on
}

var keyName = regexp.MustCompile(`^[a-z_]+$`)

// encoding/json normally accepts duplicate keys and case-insensitive aliases.
// Check exact spelling before decoding the suite and case records. Policies
// have a separate closed schema so rejection yields a readable verdict.
func strictJSON(data []byte, target any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := checkKeys(d, 0); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func checkKeys(d *json.Decoder, depth int) error {
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token != json.Delim('{') && token != json.Delim('[') {
		return nil
	}
	if depth >= 3 {
		return errors.New("nested input")
	}
	seen := map[string]bool{}
	for d.More() {
		if token == json.Delim('{') {
			k, err := d.Token()
			name, ok := k.(string)
			if err != nil || !ok || !keyName.MatchString(name) || seen[name] {
				return errors.New("invalid key")
			}
			seen[name] = true
		}
		if err := checkKeys(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func readData(inputs Inputs) (suite, []policy.Case, error) {
	var tests suite
	if len(inputs) != len(InputNames()) {
		return tests, nil, errors.New("unexpected input set")
	}
	for _, name := range InputNames() {
		data := inputs[name]
		if len(data) > MaxBytes || !utf8.Valid(data) || !json.Valid(data) {
			return tests, nil, fmt.Errorf("invalid or oversized %s", name)
		}
	}
	if strictJSON(inputs[TestsFile], &tests) != nil || !validDate(tests.EvaluationDate) || len(tests.Checks) == 0 || len(tests.Checks) > 512 {
		return tests, nil, errors.New("invalid tests.json")
	}
	seen := map[string]bool{}
	validVerdict := func(v policy.Verdict) bool {
		return v == policy.Eligible || v == policy.Ineligible || v == policy.Unknown
	}
	for i, c := range tests.Checks {
		if !c.valid(tests.EvaluationDate, seen) || !validVerdict(c.Old) || !validVerdict(c.New) {
			return tests, nil, fmt.Errorf("invalid test at index %d", i)
		}
	}
	var records []record
	if strictJSON(inputs[CasesFile], &records) != nil || len(records) == 0 || len(records) > 4096 {
		return tests, nil, errors.New("invalid cases.json")
	}
	clear(seen)
	cases := make([]policy.Case, len(records))
	for i, r := range records {
		if !r.valid(tests.EvaluationDate, seen) {
			return tests, nil, fmt.Errorf("invalid case at index %d", i)
		}
		cases[i] = policy.Case{ID: r.ID, Facts: r.facts()}
	}
	return tests, cases, nil
}
