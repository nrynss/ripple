package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"
)

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// want derives each answer from the published dates, separately from the
// cohort labels in the generator. ISO dates sort as text.
func want(c child) answer {
	a := answer{ID: c.ID, Synthetic: true, Old: "ineligible", New: "ineligible", Group: "unchanged", FollowUp: "none"}
	switch {
	case c.OtherRoute:
		a.Old, a.New = "eligible", "eligible"
	case c.DOB == nil:
		a.Old, a.New, a.Group, a.FollowUp = "unknown", "unknown", "unclear", "unclear"
	case *c.DOB > "2017-08-11":
		a.Old, a.New = "eligible", "eligible"
		if !c.Card {
			a.FollowUp = "register"
		}
	case *c.DOB > "2015-08-11":
		a.New, a.Group, a.FollowUp = "eligible", "newly_eligible", "register"
		if c.Card && *c.DOB >= "2017-07-01" {
			a.FollowUp = "extended"
		}
	}
	return a
}

func TestCorpus(t *testing.T) {
	cases, answers := corpus()
	for path, rows := range map[string]any{"cases.json": cases, "answers.json": answers} {
		encoded, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(read(t, path), append(encoded, '\n')) {
			t.Errorf("%s differs from generator", path)
		}
	}
	if len(cases) != 200 || len(answers) != 200 {
		t.Fatal("expected 200 cases and answers")
	}
	groups, followUps := map[string]int{}, map[string]int{}
	seen := map[string]bool{}
	for i, c := range cases {
		if c.ID != fmt.Sprintf("SYN-IE-%03d", i+1) || !c.Synthetic {
			t.Fatalf("invalid case %d", i)
		}
		facts := fmt.Sprint(c.Card, c.OtherRoute)
		if c.DOB != nil {
			facts += *c.DOB
			if _, err := time.Parse(time.DateOnly, *c.DOB); err != nil || *c.DOB > "2023-08-11" {
				t.Errorf("%s has an invalid date of birth %s", c.ID, *c.DOB)
			}
			if c.Card && *c.DOB <= "2009-07-01" {
				t.Errorf("%s was too old for an under-six card when it began", c.ID)
			}
		}
		if seen[facts] {
			t.Errorf("%s repeats another case", c.ID)
		}
		seen[facts] = true
		if answers[i] != want(c) {
			t.Errorf("got %+v, want %+v", answers[i], want(c))
		}
		groups[answers[i].Group]++
		followUps[answers[i].FollowUp]++
	}
	if !maps.Equal(groups, map[string]int{"newly_eligible": 98, "unchanged": 100, "unclear": 2}) {
		t.Errorf("groups %v", groups)
	}
	if !maps.Equal(followUps, map[string]int{"register": 104, "extended": 16, "none": 78, "unclear": 2}) {
		t.Errorf("follow-ups %v", followUps)
	}
}

// The inputs go to the evaluator, so they must not carry the answers.
func TestInputsHoldNoAnswers(t *testing.T) {
	var rows []map[string]any
	if err := json.Unmarshal(read(t, "cases.json"), &rows); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		for key := range row {
			switch key {
			case "id", "synthetic", "date_of_birth", "under_six_card", "other_route":
			default:
				t.Fatalf("unexpected input %q", key)
			}
		}
	}
}

// The labels hold only for the dates in the evidence registry.
func TestEvidence(t *testing.T) {
	var evidence struct {
		Versions []struct {
			Age       int    `json:"age_under"`
			Effective string `json:"effective_date"`
		} `json:"versions"`
	}
	if err := json.Unmarshal(read(t, "../../policy/ireland/evidence.json"), &evidence); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(evidence.Versions); got != "[{6 2015-07-01} {8 2023-08-11}]" {
		t.Fatalf("unexpected versions %s", got)
	}
}

func TestDocumentedExamples(t *testing.T) {
	cases, answers := corpus()
	for _, e := range []struct {
		n           int
		dob         string
		card, other bool
		group       string
		followUp    string
	}{
		{1, "2018-08-11", false, false, "unchanged", "register"},
		{4, "2017-08-12", false, false, "unchanged", "register"},
		{5, "2017-08-12", true, false, "unchanged", "none"},
		{7, "2017-08-11", false, false, "newly_eligible", "register"},
		{8, "2017-08-11", true, false, "newly_eligible", "extended"},
		{9, "2017-08-11", false, true, "unchanged", "none"},
		{11, "2017-08-10", true, false, "newly_eligible", "extended"},
		{17, "2017-07-01", true, false, "newly_eligible", "extended"},
		{20, "2017-06-30", true, false, "newly_eligible", "register"},
		{22, "2016-08-11", false, false, "newly_eligible", "register"},
		{25, "2015-08-12", false, false, "newly_eligible", "register"},
		{28, "2015-08-11", false, false, "unchanged", "none"},
		{31, "2015-08-10", false, false, "unchanged", "none"},
		{34, "", false, false, "unclear", "unclear"},
		{36, "", false, true, "unchanged", "none"},
		{199, "2017-08-11", true, true, "unchanged", "none"},
		{200, "2017-06-30", true, true, "unchanged", "none"},
	} {
		c, a := cases[e.n-1], answers[e.n-1]
		dob := ""
		if c.DOB != nil {
			dob = *c.DOB
		}
		if dob != e.dob || c.Card != e.card || c.OtherRoute != e.other || a.Group != e.group || a.FollowUp != e.followUp {
			t.Errorf("%s is %s %t %t, %+v", c.ID, dob, c.Card, c.OtherRoute, a)
		}
	}
}
