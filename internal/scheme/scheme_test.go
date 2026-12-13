package scheme

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
)

const root = "schemes/pmjay/scheme.json"

// bundle copies the embedded PM-JAY files so that a test can change them.
func bundle(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	if err := fs.WalkDir(ripple.Replay, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := fs.ReadFile(ripple.Replay, path)
		files[path] = &fstest.MapFile{Data: data}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func replace(files fstest.MapFS, path, from, to string) {
	files[path] = &fstest.MapFile{Data: bytes.Replace(files[path].Data, []byte(from), []byte(to), 1)}
}

func TestBuiltin(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	if s.EvaluationDate != "2024-10-29" || s.Name != "AB PM-JAY" || s.Templates.Language != "ml" {
		t.Fatalf("%s %s %s", s.EvaluationDate, s.Name, s.Templates.Language)
	}
	irish, err := r.Get(Ireland)
	if err != nil {
		t.Fatal(err)
	}
	if irish.EvaluationDate != "2023-08-11" || irish.Name != "Ireland GP Visit Card (children)" || irish.Templates.Language != "en" {
		t.Fatalf("%s %s %s", irish.EvaluationDate, irish.Name, irish.Templates.Language)
	}
	recorded, err := s.Recording()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Instructions().Recorded[documents.Digest(recorded.Source)]; !ok {
		t.Fatal("the recorded release has no date")
	}
	for _, id := range []string{"", "PMJAY"} {
		if _, err := r.Get(id); err == nil {
			t.Errorf("found %q", id)
		}
	}
	if _, err := NewRegistry(s, s); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Error("accepted a duplicate ID:", err)
	}
	if _, err := NewRegistry(Scheme{}); err == nil {
		t.Error("accepted a scheme without an ID")
	}
}

func TestLoadRefusesDamagedBundles(t *testing.T) {
	if _, err := Load(bundle(t), root, nil); err != nil {
		t.Fatal(err)
	}
	for name, damage := range map[string]func(fstest.MapFS){
		"changed suite": func(f fstest.MapFS) {
			replace(f, "internal/evalrun/testdata/tests.json", "1954-10-30", "1954-10-31")
		},
		"changed evidence":  func(f fstest.MapFS) { replace(f, "testdata/policy/evidence.json", "simplified", "certain") },
		"real case":         func(f fstest.MapFS) { replace(f, "testdata/cases/cases.json", "true", "false") },
		"baseline field":    func(f fstest.MapFS) { replace(f, "testdata/rules/old-policy.json", `"date"`, `"string"`) },
		"missing cases":     func(f fstest.MapFS) { delete(f, "testdata/cases/cases.json") },
		"missing template":  func(f fstest.MapFS) { delete(f, "schemes/pmjay/outreach.ml.txt") },
		"bad template":      func(f fstest.MapFS) { replace(f, "schemes/pmjay/outreach.ml.txt", "{{case_id}}", "") },
		"path outside":      func(f fstest.MapFS) { replace(f, root, "testdata/cases/cases.json", "../cases.json") },
		"newer manifest":    func(f fstest.MapFS) { replace(f, root, `"schema": 1`, `"schema": 2`) },
		"late earlier rule": func(f fstest.MapFS) { replace(f, "testdata/rules/old-policy.json", "2024-10-29", "2025-01-01") },
	} {
		files := bundle(t)
		damage(files)
		if _, err := Load(files, root, nil); err == nil {
			t.Error("accepted", name)
		}
	}
}

func TestIrishAdapterRegistered(t *testing.T) {
	baseline := policy.Policy{Version: "baseline"}
	fields := map[string]string{"age_on_date": "integer"}
	a := ireland{}
	instructions := a.Instructions(baseline, fields)
	if instructions.Programme != "Irish GP Visit Card" || instructions.Topic != "expanding free GP visit cards for children in Ireland" {
		t.Fatalf("%+v", instructions)
	}
	for _, concept := range []string{"ordinarily resident", "other_route", "medical card", "under_six_card", "income-based"} {
		if !strings.Contains(instructions.Scope, concept) {
			t.Errorf("missing Irish scope %q", concept)
		}
	}
	if strings.ContainsAny(instructions.Scope, "0123456789") || strings.Contains(instructions.Scope, "eight") {
		t.Error("the scope must not supply the new threshold or date")
	}
	if instructions.Baseline.Version != baseline.Version || len(instructions.Fields) != 1 {
		t.Fatalf("passthrough %+v", instructions)
	}
	recorded, ok := instructions.Recorded[irishExcerptSHA256]
	if !ok || recorded.Date != "2023-08-11" || recorded.Location != " — opening announcement, first body paragraph" {
		t.Fatalf("recorded %+v %v", recorded, ok)
	}
	if instructions.Source != monitor.Irish {
		t.Fatalf("Irish instructions source %v", instructions.Source)
	}
	if got := (pmjay{}).Instructions(policy.Policy{}, nil); got.Source != monitor.PIB {
		t.Fatalf("PM-JAY instructions source %v", got.Source)
	}
	if a.Source().Listing() != "https://www.gov.ie/en/department-of-health/" || a.Source() != monitor.Irish {
		t.Fatalf("Irish source %v", a.Source())
	}
	if (pmjay{}).Source() != monitor.PIB || monitor.PIB.Listing() != "https://www.pib.gov.in/allRel.aspx?lang=1&reg=3" {
		t.Fatalf("PIB source %v", (pmjay{}).Source())
	}
	if (Scheme{Adapter: a}).Source() != monitor.Irish || (Scheme{}).Source() != monitor.PIB {
		t.Fatal("scheme source routing")
	}
	source, err := fs.ReadFile(ripple.Replay, irishExcerpt)
	if err != nil || documents.Digest(source) != irishExcerptSHA256 {
		t.Fatalf("pinned excerpt %v %v", documents.Digest(source), err)
	}
	if recorded.ReviewedExclusion == "" || strings.Count(string(source), recorded.ReviewedExclusion) != 1 {
		t.Fatal("expected one reviewed exclusion in the pinned release")
	}
	recording, err := a.Recording(ripple.Replay)
	if err != nil {
		t.Fatal(err)
	}
	if documents.Digest(recording.Source) != irishExcerptSHA256 {
		t.Fatal("Recording source is not the pinned release")
	}
	rule, err := policy.Parse(recording.Rule)
	if err != nil {
		t.Fatal(err)
	}
	expansion, ok := rule.Evidence["expansion"]
	if !ok || rule.EffectiveFrom != "2023-08-11" || expansion.SourceSHA256 != irishExcerptSHA256 || expansion.Passage != "children aged under 8 in Ireland" {
		t.Fatalf("Recording rule %+v expansion %+v %v", rule, expansion, ok)
	}
	if recording.Transport == nil {
		t.Fatal("Recording has no replay transport")
	}
	if got := recording.Clock().UTC(); !got.Equal(time.Date(2023, 8, 12, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("Recording clock %v", got)
	}
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	irish, err := r.Get(Ireland)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(PMJAY); err != nil {
		t.Fatal(err)
	}
	if _, err := NewRegistry(irish, irish); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Error("accepted a duplicate Irish ID:", err)
	}
}

type irishCase struct {
	ID        string  `json:"id"`
	Synthetic bool    `json:"synthetic"`
	DOB       *string `json:"date_of_birth"`
	Card      bool    `json:"under_six_card"`
	Other     bool    `json:"other_route"`
}

type irishAnswer struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Group     string `json:"group"`
	FollowUp  string `json:"follow_up"`
}

func TestIrelandMatchesAnswers(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(Ireland)
	if err != nil {
		t.Fatal(err)
	}
	if s.EvaluationDate != "2023-08-11" {
		t.Fatalf("evaluation date %s", s.EvaluationDate)
	}
	recording, err := s.Recording()
	if err != nil {
		t.Fatal(err)
	}
	amended, err := policy.Parse(recording.Rule)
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
	var cases []irishCase
	if err := json.Unmarshal(rawCases, &cases); err != nil {
		t.Fatal(err)
	}
	var answers []irishAnswer
	if err := json.Unmarshal(rawAnswers, &answers); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 200 || len(answers) != 200 {
		t.Fatalf("got %d cases and %d answers", len(cases), len(answers))
	}
	byID := map[string]irishAnswer{}
	groups := map[string]int{}
	follows := map[string]int{}
	for _, a := range answers {
		if !a.Synthetic {
			t.Fatalf("answer %s is not synthetic", a.ID)
		}
		if _, dup := byID[a.ID]; dup {
			t.Fatalf("duplicate answer %s", a.ID)
		}
		byID[a.ID] = a
		groups[a.Group]++
		follows[a.FollowUp]++
	}
	wantGroups := map[string]int{"newly_eligible": 98, "unchanged": 100, "unclear": 2}
	wantFollows := map[string]int{"register": 104, "extended": 16, "none": 78, "unclear": 2}
	if len(groups) != len(wantGroups) || len(follows) != len(wantFollows) {
		t.Fatalf("groups %v follows %v", groups, follows)
	}
	for group, want := range wantGroups {
		if groups[group] != want {
			t.Errorf("group %s got %d want %d", group, groups[group], want)
		}
	}
	for follow, want := range wantFollows {
		if follows[follow] != want {
			t.Errorf("follow_up %s got %d want %d", follow, follows[follow], want)
		}
	}
	type eligibilityKey struct {
		dob   string
		other bool
	}
	seenEligibility := map[eligibilityKey][2]string{}
	for _, c := range cases {
		answer, ok := byID[c.ID]
		if !ok || !c.Synthetic {
			t.Fatalf("case %s has no synthetic answer", c.ID)
		}
		delete(byID, c.ID)
		facts := map[string]any{"under_six_card": c.Card, "other_route": c.Other}
		dob := "\x00missing"
		if c.DOB != nil {
			dob = *c.DOB
			facts["date_of_birth"] = *c.DOB
		}
		old, err := policy.Evaluate(s.Baseline, facts, "2023-08-11")
		if err != nil {
			t.Fatalf("%s old: %v", c.ID, err)
		}
		next, err := policy.Evaluate(amended, facts, "2023-08-11")
		if err != nil {
			t.Fatalf("%s new: %v", c.ID, err)
		}
		if string(old.Verdict) != answer.Old || string(next.Verdict) != answer.New {
			t.Errorf("%s got %s/%s want %s/%s", c.ID, old.Verdict, next.Verdict, answer.Old, answer.New)
		}
		if old.Verdict == policy.Eligible && next.Verdict != policy.Eligible {
			t.Errorf("%s lost coverage", c.ID)
		}
		key := eligibilityKey{dob: dob, other: c.Other}
		verdicts := [2]string{string(old.Verdict), string(next.Verdict)}
		if previous, found := seenEligibility[key]; found && previous != verdicts {
			t.Errorf("%s eligibility depends on under_six_card within %v", c.ID, key)
		}
		seenEligibility[key] = verdicts
	}
	if len(byID) != 0 {
		t.Fatalf("%d answers had no case", len(byID))
	}
}

func TestIrelandInclusiveUpperBoundMutant(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(Ireland)
	if err != nil {
		t.Fatal(err)
	}
	recording, err := s.Recording()
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := fs.ReadFile(ripple.Replay, s.Files.Baseline)
	if err != nil {
		t.Fatal(err)
	}
	inputs := func(newPolicy []byte) evalrun.Inputs {
		return evalrun.Inputs{
			evalrun.SchemeFile: s.Manifest, evalrun.OldPolicyFile: baseline,
			evalrun.NewPolicyFile: newPolicy, evalrun.TestsFile: s.Tests, evalrun.CasesFile: s.Cases,
		}
	}
	report, err := evalrun.Run(inputs(recording.Rule))
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalrun.Pass || report.Tests != evalrun.Pass {
		t.Fatalf("unmutated run %+v", report)
	}
	const snippet = "\"op\": \"lt\",\n        \"field\": \"age_on_date\",\n        \"value\": 8,\n        \"clause_id\": \"expansion\""
	mutated := bytes.Replace(recording.Rule, []byte(snippet), []byte(strings.Replace(snippet, `"op": "lt"`, `"op": "lte"`, 1)), 1)
	if bytes.Equal(mutated, recording.Rule) {
		t.Fatal("inclusive-bound mutant did not change the reviewed rule")
	}
	report, err = evalrun.Run(inputs(mutated))
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != evalrun.Fail {
		t.Fatalf("lte age_on_date 8 mutant passed: %+v", report)
	}
	// The first 8th-birthday check (index 10 in suite order) expects an
	// ineligible child on the eighth birthday to stay ineligible; the
	// inclusive mutant wrongly makes that child eligible.
	if want := "expected ineligible/ineligible, got ineligible/eligible"; !strings.Contains(report.Reason, want) {
		t.Fatalf("mutant reason %q does not contain %q", report.Reason, want)
	}
}

type pmjayCaseRow struct {
	ID         string  `json:"id"`
	Synthetic  bool    `json:"synthetic"`
	DOB        *string `json:"date_of_birth"`
	Previously bool    `json:"previously_eligible"`
}

type pmjayAnswerRow struct {
	ID        string `json:"id"`
	Synthetic bool   `json:"synthetic"`
	Old       string `json:"old"`
	New       string `json:"new"`
	Group     string `json:"group"`
}

// TestPMJAYMatchesAnswers is the PM-JAY counterpart of
// TestIrelandMatchesAnswers: the registered baseline and its recorded
// amendment, evaluated at the scheme's fixed date, reproduce every
// hand-labelled answer for the 200 synthetic cases.
func TestPMJAYMatchesAnswers(t *testing.T) {
	r, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Get(PMJAY)
	if err != nil {
		t.Fatal(err)
	}
	if s.EvaluationDate != "2024-10-29" {
		t.Fatalf("evaluation date %s", s.EvaluationDate)
	}
	recording, err := s.Recording()
	if err != nil {
		t.Fatal(err)
	}
	amended, err := policy.Parse(recording.Rule)
	if err != nil {
		t.Fatal(err)
	}
	rawCases, err := fs.ReadFile(ripple.Replay, "testdata/cases/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	// The PM-JAY answer key is not part of the embedded replay FS, so
	// read it from the repository tree. Resolve the root from this test
	// file's location, not the working directory, so a compiled test
	// binary run from any cwd still finds it.
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate scheme_test.go for the repository root")
	}
	answersPath := filepath.Join(filepath.Dir(thisFile), "..", "..", "testdata", "cases", "answers.json")
	if _, err := os.Stat(answersPath); err != nil {
		// A -trimpath build records the module path instead of a
		// filesystem path for this file, so the Caller-derived root
		// does not exist. Fall back to walking up from the working
		// and executable directories to the tree holding this test.
		findRoot := func(start string) string {
			dir, err := filepath.Abs(start)
			if err != nil {
				return ""
			}
			for {
				if _, err := os.Stat(filepath.Join(dir, "internal", "scheme", "scheme_test.go")); err == nil {
					return filepath.Join(dir, "testdata", "cases", "answers.json")
				}
				parent := filepath.Dir(dir)
				if parent == dir {
					return ""
				}
				dir = parent
			}
		}
		answersPath = findRoot(".")
		if answersPath == "" {
			if exe, err := os.Executable(); err == nil {
				answersPath = findRoot(filepath.Dir(exe))
			}
		}
		if answersPath == "" {
			t.Fatal("cannot locate testdata/cases/answers.json from scheme_test.go")
		}
	}
	rawAnswers, err := os.ReadFile(answersPath)
	if err != nil {
		t.Fatal(err)
	}
	var cases []pmjayCaseRow
	if err := json.Unmarshal(rawCases, &cases); err != nil {
		t.Fatal(err)
	}
	var answers []pmjayAnswerRow
	if err := json.Unmarshal(rawAnswers, &answers); err != nil {
		t.Fatal(err)
	}
	if len(cases) != 200 || len(answers) != 200 {
		t.Fatalf("got %d cases and %d answers", len(cases), len(answers))
	}
	byID := map[string]pmjayAnswerRow{}
	groups := map[string]int{}
	for _, a := range answers {
		if !a.Synthetic {
			t.Fatalf("answer %s is not synthetic", a.ID)
		}
		if _, dup := byID[a.ID]; dup {
			t.Fatalf("duplicate answer %s", a.ID)
		}
		byID[a.ID] = a
		groups[a.Group]++
	}
	wantGroups := map[string]int{"newly_eligible": 50, "unchanged": 149, "unclear": 1}
	if len(groups) != len(wantGroups) {
		t.Fatalf("groups %v", groups)
	}
	for group, want := range wantGroups {
		if groups[group] != want {
			t.Errorf("group %s got %d want %d", group, groups[group], want)
		}
	}
	for _, c := range cases {
		answer, ok := byID[c.ID]
		if !ok || !c.Synthetic {
			t.Fatalf("case %s has no synthetic answer", c.ID)
		}
		delete(byID, c.ID)
		facts := map[string]any{"previously_eligible": c.Previously}
		if c.DOB != nil {
			facts["date_of_birth"] = *c.DOB
		}
		old, err := policy.Evaluate(s.Baseline, facts, "2024-10-29")
		if err != nil {
			t.Fatalf("%s old: %v", c.ID, err)
		}
		next, err := policy.Evaluate(amended, facts, "2024-10-29")
		if err != nil {
			t.Fatalf("%s new: %v", c.ID, err)
		}
		if string(old.Verdict) != answer.Old || string(next.Verdict) != answer.New {
			t.Errorf("%s got %s/%s want %s/%s", c.ID, old.Verdict, next.Verdict, answer.Old, answer.New)
		}
		if old.Verdict == policy.Eligible && next.Verdict != policy.Eligible {
			t.Errorf("%s lost coverage", c.ID)
		}
	}
	if len(byID) != 0 {
		t.Fatalf("%d answers had no case", len(byID))
	}
}
