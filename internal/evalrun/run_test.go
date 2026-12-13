package evalrun

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/nrynss/ripple/internal/policy"
)

func fixture(t *testing.T) Inputs {
	t.Helper()
	inputs := Inputs{}
	for name, path := range map[string]string{
		SchemeFile:    "../../schemes/pmjay/scheme.json",
		OldPolicyFile: "../../testdata/rules/old-policy.json",
		NewPolicyFile: "../../testdata/rules/new-policy.json",
		CasesFile:     "../../testdata/cases/cases.json",
		TestsFile:     "testdata/tests.json",
	} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		inputs[name] = data
	}
	return inputs
}

func TestRepeatableReport(t *testing.T) {
	inputs := fixture(t)
	dir := t.TempDir()
	for name, data := range inputs {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func() []byte {
		t.Helper()
		if err := RunDir(dir); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(filepath.Join(dir, ResultsFile))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	first := run()
	if !bytes.Equal(first, run()) {
		t.Fatal("different results")
	}
	var r Report
	if err := json.Unmarshal(first, &r); err != nil {
		t.Fatal(err)
	}
	if r.Status != Pass || r.Validation != Pass || r.Tests != Pass || r.Comparison == nil || len(r.Comparison.Changes) != 200 || r.Comparison.Counts[policy.NewlyEligible] != 50 || r.Scheme != "pmjay" || r.SchemeVersion != "1" {
		t.Fatalf("run did not pass: %s", r.Reason)
	}
	for name, data := range inputs {
		if r.InputSHA256[name] != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Errorf("digest mismatch for %s", name)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, NewPolicyFile), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RunDir(dir); err == nil {
		t.Fatal("corrupt rerun succeeded")
	}
	if _, err := os.Stat(filepath.Join(dir, ResultsFile)); !os.IsNotExist(err) {
		t.Fatal("stale report")
	}
}

func TestPolicyRejection(t *testing.T) {
	for _, tc := range []struct {
		from, to, validation, tests string
		witness                     bool
	}{
		{`"gte"`, `"execute"`, Fail, Skipped, false},
		{`"any"`, `"all"`, Pass, Fail, true},
		{`"value": 70`, `"value": 71`, Pass, Fail, false},
	} {
		inputs := fixture(t)
		inputs[NewPolicyFile] = bytes.Replace(inputs[NewPolicyFile], []byte(tc.from), []byte(tc.to), 1)
		r, err := Run(inputs)
		if err != nil || r.Status != Fail || r.Validation != tc.validation || r.Tests != tc.tests || r.Comparison != nil || r.Reason == "" || (r.Counterexample != nil) != tc.witness || len(r.InputSHA256) != 5 {
			t.Fatalf("bad rejection for %s: %+v, %v", tc.to, r, err)
		}
	}
}

func TestInvalidTransport(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{OldPolicyFile, `{`, `!`},
		{NewPolicyFile, `{`, `{}{`},
		{TestsFile, `"evaluation_date"`, `"Evaluation_date"`},
		{TestsFile, `"checks"`, `"checks":[],"checks"`},
		{TestsFile, `"eligible"`, `"eligible?"`},
		{CasesFile, `"id"`, `"id":"fake","\u0069d"`},
		{CasesFile, `"id"`, `"ID"`},
		{CasesFile, `"id"`, `"unrecognized":42,"id"`},
		{CasesFile, `"synthetic": true`, `"synthetic":false`},
		{CasesFile, `"previously_eligible": false`, `"previously_eligible":null`},
		{CasesFile, `"SYN-002"`, `"SYN-001"`},
		{CasesFile, `"1954-10-30"`, `"1954-02-30"`},
	} {
		inputs := fixture(t)
		inputs[tc.name] = bytes.Replace(inputs[tc.name], []byte(tc.from), []byte(tc.to), 1)
		if _, err := Run(inputs); err == nil {
			t.Errorf("accepted %s in %s", tc.to, tc.name)
		}
	}
}
