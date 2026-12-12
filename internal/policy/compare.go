package policy

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"time"
)

type Group string

const (
	NewlyEligible     Group = "newly_eligible"
	LosingEligibility Group = "losing_eligibility"
	Unchanged         Group = "unchanged"
	Unclear           Group = "unclear"
)

// Case keeps identity separate from the facts visible to expressions.
type Case struct {
	ID    string
	Facts map[string]any
}

type Change struct {
	ID    string `json:"id"`
	Old   Result `json:"old"`
	New   Result `json:"new"`
	Group Group  `json:"group"`
}

type Comparison struct {
	EvaluationDate string        `json:"evaluation_date"`
	Counts         map[Group]int `json:"counts"`
	Changes        []Change      `json:"changes"`
}

func Classify(old, new Verdict) Group {
	switch {
	case old == Eligible && new == Ineligible:
		return LosingEligibility
	case old == Ineligible && new == Eligible:
		return NewlyEligible
	case old == new && (old == Eligible || old == Ineligible):
		return Unchanged
	default:
		return Unclear
	}
}

// Compare evaluates all cases in input order, including cases that had no
// dependency on any changed clause. No partial results survive a failure.
func Compare(old, new Policy, cases []Case, on string) (Comparison, error) {
	if len(cases) == 0 {
		return Comparison{}, invalid("$.cases", "expected at least one case")
	}
	seen := make(map[string]bool, len(cases))
	c := Comparison{
		EvaluationDate: on,
		Counts:         map[Group]int{NewlyEligible: 0, LosingEligibility: 0, Unchanged: 0, Unclear: 0},
		Changes:        make([]Change, 0, len(cases)),
	}
	for i, item := range cases {
		if strings.TrimSpace(item.ID) == "" || seen[item.ID] {
			return Comparison{}, invalid(fmt.Sprintf("$.cases[%d].id", i), "expected a unique nonempty ID")
		}
		seen[item.ID] = true
		before, err := Evaluate(old, item.Facts, on)
		if err != nil {
			return Comparison{}, fmt.Errorf("case %d old policy: %w", i, err)
		}
		after, err := Evaluate(new, item.Facts, on)
		if err != nil {
			return Comparison{}, fmt.Errorf("case %d new policy: %w", i, err)
		}
		group := Classify(before.Verdict, after.Verdict)
		c.Counts[group]++
		c.Changes = append(c.Changes, Change{item.ID, before, after, group})
	}
	return c, nil
}

// Counterexample contains only generated facts, never a household record.
type Counterexample struct {
	Facts map[string]any `json:"facts"`
	Old   Verdict        `json:"old"`
	New   Verdict        `json:"new"`
}

// CheckPreserved requires both policies to cover everyone with the given facts,
// independently of the submitted caseload. The smallest witness, the given
// facts alone, goes first. Later ones add generated dates and booleans. A
// transition from eligible to unknown also violates preservation.
func CheckPreserved(old, new Policy, given map[string]any, on string, seed uint64) (*Counterexample, error) {
	if !validDate(on) {
		return nil, invalid("$.evaluation_date", "invalid date")
	}
	date, _ := time.Parse(time.DateOnly, on)
	rng := rand.New(rand.NewPCG(seed, 1))
	for i := 0; i <= 256; i++ {
		facts := maps.Clone(given)
		for _, name := range slices.Sorted(maps.Keys(old.Fields)) {
			if _, fixed := given[name]; fixed || i == 0 {
				continue
			}
			switch old.Fields[name] {
			case "date":
				// Sample up to 120 years before evaluation without crossing year one.
				days := rng.IntN(min(120*365, (date.Year()-1)*365+date.YearDay()))
				facts[name] = date.AddDate(0, 0, -days).Format(time.DateOnly)
			case "boolean":
				if n := rng.IntN(3); n != 2 {
					facts[name] = n == 1
				}
			}
		}
		before, err := Evaluate(old, facts, on)
		if err != nil {
			return nil, err
		}
		after, err := Evaluate(new, facts, on)
		if err != nil {
			return nil, err
		}
		if before.Verdict != Eligible || after.Verdict != Eligible {
			return &Counterexample{facts, before.Verdict, after.Verdict}, nil
		}
	}
	return nil, nil
}
