package e2e

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/scheme"
)

// Both registered schemes pass through one evaluator binary. The point is
// the single binary path used for both runs: neither country has a branch
// in the shared evaluator, only its own manifest and data files.
func TestBothCountriesSameEvaluatorBinary(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(root, "ripple-eval")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-o", binary, "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("evaluator build: %v %s", err, b)
	}
	registry, err := scheme.Builtin()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		id             string
		evaluationDate string
	}{
		{scheme.PMJAY, "2024-10-29"},
		{scheme.Ireland, "2023-08-11"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			s, err := registry.Get(tc.id)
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
			stage := filepath.Join(root, tc.id)
			if err := os.MkdirAll(stage, 0o700); err != nil {
				t.Fatal(err)
			}
			inputs := evalrun.Inputs{
				evalrun.SchemeFile:    s.Manifest,
				evalrun.OldPolicyFile: baseline,
				evalrun.NewPolicyFile: recording.Rule,
				evalrun.TestsFile:     s.Tests,
				evalrun.CasesFile:     s.Cases,
			}
			for name, data := range inputs {
				if err := os.WriteFile(filepath.Join(stage, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			run := exec.CommandContext(t.Context(), binary, "run")
			run.Dir = stage
			if b, err := run.CombinedOutput(); err != nil {
				t.Fatalf("the shared evaluator binary rejected %s: %v %s", tc.id, err, b)
			}
			raw, err := os.ReadFile(filepath.Join(stage, evalrun.ResultsFile))
			if err != nil {
				t.Fatal(err)
			}
			var report evalrun.Report
			if err := json.Unmarshal(raw, &report); err != nil {
				t.Fatal(err)
			}
			if report.Status != evalrun.Pass || report.Scheme != tc.id || report.EvaluationDate != tc.evaluationDate {
				t.Fatalf("report %+v", report)
			}
		})
	}
}
