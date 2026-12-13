package scheme

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"

	"github.com/nrynss/ripple"
)

// The guidance follow_up must reproduce the hand-labelled #65 answer key
// for every synthetic Irish case, without touching eligibility.
func TestIrelandGuidanceMatchesAnswers(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(Ireland)
	if err != nil {
		t.Fatal(err)
	}
	rawCases, err := fs.ReadFile(ripple.Replay, "testdata/cases/ireland/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	rawAnswers, err := fs.ReadFile(ripple.Replay, "testdata/cases/ireland/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []map[string]any
	if err := json.Unmarshal(rawCases, &cases); err != nil {
		t.Fatal(err)
	}
	var answers []struct {
		ID       string `json:"id"`
		FollowUp string `json:"follow_up"`
	}
	if err := json.Unmarshal(rawAnswers, &answers); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, a := range answers {
		want[a.ID] = a.FollowUp
	}
	if len(cases) != 200 || len(want) != 200 {
		t.Fatalf("got %d cases and %d answers", len(cases), len(want))
	}
	for _, row := range cases {
		id, _ := row["id"].(string)
		got, ok := s.Guidance(row)
		if !ok {
			t.Fatalf("%s: Ireland must supply guidance", id)
		}
		if got.FollowUp != want[id] {
			t.Errorf("%s follow_up = %q, want %q (guidance %+v)", id, got.FollowUp, want[id], got)
		}
		if got.Title == "" || got.Body == "" {
			t.Errorf("%s guidance lacks title or body: %+v", id, got)
		}
		switch got.FollowUp {
		case "register", "extended":
			if got.Link != hseUnder8URL || got.LinkLabel != hseUnder8Label {
				t.Errorf("%s %s link = %q/%q", id, got.FollowUp, got.Link, got.LinkLabel)
			}
		default:
			if got.Link != "" || got.LinkLabel != "" {
				t.Errorf("%s %s unexpectedly links %q", id, got.FollowUp, got.Link)
			}
		}
		if got.FollowUp == "extended" && (strings.Contains(got.Body, "needs to be registered") ||
			strings.Contains(got.Body, "must register") || strings.Contains(got.Body, "needs to register")) {
			t.Errorf("%s extended body tells the family to register: %q", id, got.Body)
		}
	}
}

func TestIrelandGuidanceBoundaries(t *testing.T) {
	const evalDate = "2023-08-11"
	facts := func(dob any, card, other any) map[string]any {
		f := map[string]any{"under_six_card": card, "other_route": other}
		if dob != nil {
			f["date_of_birth"] = dob
		}
		return f
	}
	for _, tc := range []struct {
		name     string
		facts    map[string]any
		eval     string
		want     string
		contains []string
		link     bool
	}{
		{"other route without a date of birth", facts(nil, false, true), evalDate, "none", []string{"already covered another way", "does not need to register"}, false},
		{"other route overrides registration", facts("2017-08-12", false, true), evalDate, "none", []string{"does not need to register"}, false},
		{"missing date of birth", facts(nil, false, false), evalDate, "unclear", []string{"date of birth is missing"}, false},
		{"malformed date of birth", facts("2017-13-01", false, false), evalDate, "unclear", []string{"cannot be read"}, false},
		{"malformed other route", facts("2017-08-11", false, "yes"), evalDate, "unclear", nil, false},
		{"malformed card flag", facts("2017-07-01", "yes", false), evalDate, "unclear", nil, false},
		{"malformed evaluation date", facts("2017-07-01", true, false), "2023/08/11", "unclear", nil, false},
		{"sixth birthday today with card", facts("2017-08-11", true, false), evalDate, "extended", []string{"on or after 1 July 2023", "extended automatically", "does not need to register"}, true},
		{"sixth birthday today without card", facts("2017-08-11", false, false), evalDate, "register", []string{"needs to be registered for an under-8s GP visit card"}, true},
		{"eighth birthday today", facts("2015-08-11", false, false), evalDate, "none", []string{"On 11 August 2023 the child is 8 or older", "does not apply"}, false},
		{"day before eighth birthday", facts("2015-08-12", false, false), evalDate, "register", []string{"needs to be registered"}, true},
		{"day before sixth birthday with card", facts("2017-08-12", true, false), evalDate, "none", []string{"already has an under-six GP visit card", "does not need to register again"}, false},
		{"day before sixth birthday without card", facts("2017-08-12", false, false), evalDate, "register", []string{"under 6", "needs to be registered for a GP visit card", "PPS number"}, true},
		{"turned six on the cut-over", facts("2017-07-01", true, false), evalDate, "extended", []string{"on or after 1 July 2023", "does not need to register"}, true},
		{"turned six before the cut-over", facts("2017-06-30", true, false), evalDate, "register", []string{"turned 6 before 1 July 2023", "ended on the sixth birthday", "needs to be registered"}, true},
		{"leap-day date of birth", facts("2016-02-29", true, false), evalDate, "register", []string{"before 1 July 2023"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := (ireland{}).Guidance(tc.facts, tc.eval)
			if !ok || got.FollowUp != tc.want {
				t.Fatalf("got %+v ok=%v, want follow_up %q", got, ok, tc.want)
			}
			for _, want := range tc.contains {
				if !strings.Contains(got.Body, want) {
					t.Errorf("body %q lacks %q", got.Body, want)
				}
			}
			if tc.link && (got.Link != hseUnder8URL || got.LinkLabel != hseUnder8Label) {
				t.Errorf("link = %q/%q", got.Link, got.LinkLabel)
			}
			if !tc.link && (got.Link != "" || got.LinkLabel != "") {
				t.Errorf("unexpected link %q/%q", got.Link, got.LinkLabel)
			}
			if tc.want == "extended" || tc.want == "none" {
				for _, forbidden := range []string{"needs to be registered", "must register", "needs to register"} {
					if strings.Contains(got.Body, forbidden) {
						t.Errorf("%s body instructs registration: %q", tc.want, got.Body)
					}
				}
			}
		})
	}
}

func TestGuidanceUnsupportedSchemes(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	pmjayScheme, err := r.Get(PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pmjayScheme.Guidance(map[string]any{"date_of_birth": "1954-10-29"}); ok {
		t.Error("PM-JAY must not supply guidance")
	}
	if _, ok := (Scheme{}).Guidance(nil); ok {
		t.Error("a scheme without an adapter must not supply guidance")
	}
	if _, ok := (Scheme{Adapter: pmjay{}, EvaluationDate: "2024-10-29"}).Guidance(nil); ok {
		t.Error("the PM-JAY adapter must not supply guidance")
	}
}
