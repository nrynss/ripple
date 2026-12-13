package impact

import (
	"context"
	"encoding/json"
	"maps"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/policy"
)

// Version zero supported only PM-JAY. Verify the original binding against
// the archived run, and all pins against an already published human approval.
// The old evaluator digest stays part of both records, never replaced with
// the installed binary's digest. Unapproved previews cannot take this path.
func (m Manifest) legacyActive(ctx context.Context, db *sqlite.DB, binding string) bool {
	h := m.Report.InputSHA256
	if m.Report.SchemeVersion != "" || len(h) != 4 || h[evalrun.SchemeFile] != "" {
		return false
	}
	data, _ := json.Marshal([]string{m.RunID, m.BaseCommit, m.CandidateCommit, m.EvaluatorSHA256,
		m.DatasetSHA256, m.EvaluationDate, m.Mode, m.OutputSHA256, h[evalrun.OldPolicyFile],
		h[evalrun.NewPolicyFile], h[evalrun.TestsFile], h[evalrun.CasesFile]})
	if digest(data) != binding {
		return false
	}
	var ok bool
	err := db.Reader().QueryRowContext(ctx, `SELECT EXISTS(SELECT 1`+activeRun+`
 AND p.scheme='pmjay' AND a.id=? AND a.reviewer<>'' AND EXISTS (
 SELECT 1 FROM activation_intents i WHERE i.approval_id=a.id AND i.scheme=p.scheme
 AND i.candidate_commit=p.active_commit AND i.base_commit=? AND i.evaluator_sha256=?
 AND i.output_sha256=? AND i.dataset_sha256=? AND i.evaluation_date=? AND i.mode=?))`,
		m.RunID, m.CandidateCommit, m.BaseCommit, m.EvaluatorSHA256, m.OutputSHA256,
		m.DatasetSHA256, m.EvaluationDate, m.Mode).Scan(&ok)
	return err == nil && ok
}

// Compare the fresh evaluation in the exact pre-scheme wire format. Only
// the original PM-JAY migration is allowed. All four input digests, tests,
// case IDs, verdicts and traces must reproduce the approved result.
func (m Manifest) matchesLegacyReport(report evalrun.Report) bool {
	const originalManifest = "b492e75897be8b99d0bf290128584e99ad277795adbc889219c72d3020560065"
	if report.InputSHA256[evalrun.SchemeFile] != originalManifest {
		return false
	}
	inputs := maps.Clone(report.InputSHA256)
	delete(inputs, evalrun.SchemeFile)
	raw, err := json.Marshal(struct {
		Status         string             `json:"status"`
		Validation     string             `json:"validation"`
		Tests          string             `json:"tests"`
		EvaluationDate string             `json:"evaluation_date"`
		InputSHA256    map[string]string  `json:"input_sha256"`
		Comparison     *policy.Comparison `json:"comparison"`
	}{report.Status, report.Validation, report.Tests, report.EvaluationDate, inputs, report.Comparison})
	return err == nil && digest(raw) == m.OutputSHA256
}
