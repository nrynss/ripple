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
	SchemeFile    = "scheme.json"
	OldPolicyFile = "old-policy.json"
	NewPolicyFile = "new-policy.json"
	TestsFile     = "tests.json"
	CasesFile     = "cases.json"
	ResultsFile   = "results.json"
	MaxBytes      = 8 << 20
)

// InputNames returns the complete set in validation order.
func InputNames() []string {
	return []string{SchemeFile, OldPolicyFile, NewPolicyFile, TestsFile, CasesFile}
}

type Inputs map[string][]byte

// record is one synthetic household. Its facts are exactly the scheme's fields.
type record struct {
	ID    string
	Facts map[string]any
}

type check struct {
	record
	Old, New policy.Verdict
}

type suite struct {
	EvaluationDate string           `json:"evaluation_date"`
	Checks         []map[string]any `json:"checks"`
}

func validDate(s string) bool {
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Year() > 0
}

// read checks one row against the scheme. Missing and null facts are unknown,
// and only a fact that the scheme does not require may be either.
func (s Scheme) read(row map[string]any, on string, seen map[string]bool) (record, bool) {
	id, _ := row["id"].(string)
	if id != strings.TrimSpace(id) || id == "" || len(id) > 128 || seen[id] || row["synthetic"] != true {
		return record{}, false
	}
	seen[id] = true
	r := record{id, map[string]any{}}
	for name := range row {
		if _, known := s.Fields[name]; !known && name != "id" && name != "synthetic" {
			return record{}, false
		}
	}
	for name, f := range s.Fields {
		value := row[name]
		if value == nil {
			if f.Required {
				return record{}, false
			}
			continue
		}
		if !policy.ValidLiteral(f.Type, value) || f.Type == "date" && value.(string) > on {
			return record{}, false
		}
		r.Facts[name] = value
	}
	return r, true
}

var keyName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// encoding/json normally accepts duplicate keys and case-insensitive aliases.
// Check exact spelling before decoding the suite and case records. Policies
// have a separate closed schema so rejection yields a readable verdict.
func strictJSON(data []byte, target any, depth int) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := checkKeys(d, depth); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	decoder.UseNumber()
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
	if depth == 0 {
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
		if err := checkKeys(d, depth-1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

// data is every input except the two policies, which get a readable verdict.
type data struct {
	scheme Scheme
	date   string
	checks []check
	cases  []policy.Case
}

func readData(inputs Inputs) (data, error) {
	if len(inputs) != len(InputNames()) {
		return data{}, errors.New("unexpected input set")
	}
	for _, name := range InputNames() {
		raw := inputs[name]
		if len(raw) > MaxBytes || !utf8.Valid(raw) || !json.Valid(raw) {
			return data{}, fmt.Errorf("invalid or oversized %s", name)
		}
	}
	scheme, err := ParseScheme(inputs[SchemeFile])
	if err != nil {
		return data{}, err
	}
	d := data{scheme: scheme}
	var tests suite
	if strictJSON(inputs[TestsFile], &tests, 3) != nil || !validDate(tests.EvaluationDate) || len(tests.Checks) == 0 || len(tests.Checks) > 512 {
		return data{}, errors.New("invalid tests.json")
	}
	d.date = tests.EvaluationDate
	verdict := func(v any) (policy.Verdict, bool) {
		s, _ := v.(string)
		r := policy.Verdict(s)
		return r, r == policy.Eligible || r == policy.Ineligible || r == policy.Unknown
	}
	seen := map[string]bool{}
	for i, row := range tests.Checks {
		old, ok1 := verdict(row["old"])
		next, ok2 := verdict(row["new"])
		delete(row, "old")
		delete(row, "new")
		r, ok := scheme.read(row, d.date, seen)
		if !ok || !ok1 || !ok2 {
			return data{}, fmt.Errorf("invalid test at index %d", i)
		}
		d.checks = append(d.checks, check{r, old, next})
	}
	var rows []map[string]any
	if strictJSON(inputs[CasesFile], &rows, 3) != nil || len(rows) == 0 || len(rows) > 4096 {
		return data{}, errors.New("invalid cases.json")
	}
	clear(seen)
	for i, row := range rows {
		r, ok := scheme.read(row, d.date, seen)
		if !ok {
			return data{}, fmt.Errorf("invalid case at index %d", i)
		}
		d.cases = append(d.cases, policy.Case{ID: r.ID, Facts: r.Facts})
	}
	return d, nil
}

// Check validates a bundle's manifest, suite and cases without judging any
// amendment, and returns the suite's fixed evaluation date.
func Check(inputs Inputs) (string, error) {
	d, err := readData(inputs)
	if err != nil {
		return "", err
	}
	for _, name := range []string{OldPolicyFile, NewPolicyFile} {
		p, err := policy.Parse(inputs[name])
		if err != nil {
			return "", err
		}
		if !d.scheme.accepts(p) {
			return "", errors.New("policy fields differ from the scheme")
		}
		if _, err := policy.Evaluate(p, nil, d.date); err != nil {
			return "", err
		}
	}
	return d.date, nil
}
