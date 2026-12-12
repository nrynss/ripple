package policy

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
)

type Verdict string

const (
	Eligible   Verdict = "eligible"
	Ineligible Verdict = "ineligible"
	Unknown    Verdict = "unknown"
)

type Truth string

const (
	True          Truth = "true"
	False         Truth = "false"
	Indeterminate Truth = "unknown"
)

// Step records one node in postorder. Paths disambiguate predicates sharing
// a citation. The trace never copies raw household values.
type Step struct {
	Path     string `json:"path"`
	Op       string `json:"op"`
	Field    string `json:"field,omitempty"`
	ClauseID string `json:"clause_id,omitempty"`
	Outcome  Truth  `json:"outcome"`
	Reason   string `json:"reason"`
}

type Result struct {
	Verdict Verdict  `json:"verdict"`
	Matched []string `json:"matched"`
	Failed  []string `json:"failed"`
	Missing []string `json:"missing"`
	Trace   []Step   `json:"trace"`
}

// Evaluate applies a version on an explicit YYYY-MM-DD date. Only declared
// fields are read. Decode JSON facts with UseNumber to preserve integer precision.
// A missing or null fact makes a comparison unknown. The explicit present
// predicate tests whether a fact exists, so it can return false for missing data.
func Evaluate(p Policy, facts map[string]any, on string) (Result, error) {
	if err := Validate(p); err != nil {
		return Result{}, err
	}
	if !validDate(on) || on < p.EffectiveFrom || p.EffectiveUntil != "" && on >= p.EffectiveUntil {
		return Result{}, invalid("$.evaluation_date", "expected a valid date within the policy interval")
	}
	for _, name := range slices.Sorted(maps.Keys(p.Fields)) {
		value := facts[name]
		if value == nil {
			continue
		}
		if !validLiteral(p.Fields[name], value) {
			return Result{}, invalid("$.facts."+name, "expected "+p.Fields[name])
		}
		if name == "date_of_birth" && value.(string) > on {
			return Result{}, invalid("$.facts.date_of_birth", "birth is after evaluation date")
		}
	}

	r := Result{Matched: []string{}, Failed: []string{}, Missing: []string{}}
	switch r.visit(p.Expression, "$.expression", facts, on) {
	case True:
		r.Verdict = Eligible
	case False:
		r.Verdict = Ineligible
	case Indeterminate:
		r.Verdict = Unknown
	}
	r.Matched = unique(r.Matched)
	r.Failed = unique(r.Failed)
	r.Missing = unique(r.Missing)
	return r, nil
}

// Preserve first-seen order even when a clause spans multiple predicates.
func unique(values []string) []string {
	seen := make(map[string]bool)
	return slices.DeleteFunc(values, func(v string) bool {
		if seen[v] {
			return true
		}
		seen[v] = true
		return false
	})
}

func (r *Result) visit(e Expr, path string, facts map[string]any, on string) Truth {
	step := Step{Path: path, Op: e.Op, Field: e.Field, ClauseID: e.ClauseID}
	switch e.Op {
	case "not":
		child := r.visit(e.Children[0], path+".children[0]", facts, on)
		step.Outcome = Indeterminate
		if child == True {
			step.Outcome = False
		} else if child == False {
			step.Outcome = True
		}
		step.Reason = "negated " + string(child)
	case "all", "any":
		// Visit every branch so a decisive match never hides a missing fact.
		decisive, initial := False, True
		if e.Op == "any" {
			decisive, initial = True, False
		}
		step.Outcome = initial
		step.Reason = "all children " + string(initial)
		for i, c := range e.Children {
			childPath := fmt.Sprintf("%s.children[%d]", path, i)
			outcome := r.visit(c, childPath, facts, on)
			if step.Outcome != decisive && (outcome == decisive || outcome == Indeterminate) {
				step.Outcome = outcome
				step.Reason = childPath + " is " + string(outcome)
			}
		}
	default:
		raw := e.Field
		if raw == "age_on_date" {
			raw = "date_of_birth"
		}
		value := facts[raw]
		if value == nil {
			r.Missing = append(r.Missing, raw)
			step.Outcome = Indeterminate
			if e.Op == "present" {
				step.Outcome = False
			}
			step.Reason = "missing " + raw
		} else {
			if e.Field == "age_on_date" {
				value = ageOn(value.(string), on)
			}
			if matches(e, value) {
				step.Outcome = True
				step.Reason = "predicate matched"
			} else {
				step.Outcome = False
				step.Reason = "predicate failed"
			}
		}
		switch step.Outcome {
		case True:
			r.Matched = append(r.Matched, e.ClauseID)
		case False:
			r.Failed = append(r.Failed, e.ClauseID)
		}
	}
	r.Trace = append(r.Trace, step)
	return step.Outcome
}

// Both operands have already been checked against the same scalar type.
func scalar(v any) any {
	switch n := v.(type) {
	case int:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return v
	}
}

func matches(e Expr, value any) bool {
	left := scalar(value)
	switch e.Op {
	case "present":
		return true
	case "in":
		return slices.ContainsFunc(e.Value.([]any), func(v any) bool { return left == scalar(v) })
	case "eq":
		return left == scalar(e.Value)
	case "ne":
		return left != scalar(e.Value)
	}
	right := scalar(e.Value)
	var order int
	switch v := left.(type) {
	case int64:
		order = cmp.Compare(v, right.(int64))
	case string:
		order = cmp.Compare(v, right.(string)) // ISO dates sort chronologically.
	}
	switch e.Op {
	case "lt":
		return order < 0
	case "lte":
		return order <= 0
	case "gt":
		return order > 0
	case "gte":
		return order >= 0
	}
	panic("unvalidated policy operation")
}
