package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
)

// Recreate the successful four-input artifact and binding from 7e2eac2.
// Its independent digest pins the actual pre-upgrade wire format. The old
// evaluator intentionally differs from the one installed on restart.
func preSchemeRun(t *testing.T, a *API, id string) {
	t.Helper()
	m, err := impact.LoadManifest(t.Context(), a.db, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(m.Report)
	if err != nil {
		t.Fatal(err)
	}
	h := m.Report.InputSHA256
	raw = bytes.Replace(raw, []byte(`"scheme":"pmjay","scheme_version":"1",`), nil, 1)
	raw = bytes.Replace(raw, []byte(`"scheme.json":"`+h[evalrun.SchemeFile]+`",`), nil, 1)
	const original = "8a8f1254284dc18022e11b6782e2488fff176548ec88b0d5dc1b27eec92db3f8"
	if digest(raw) != original {
		t.Fatalf("fixture does not reproduce 7e2eac2: %s", digest(raw))
	}
	old := digest([]byte("old-evaluator"))
	binding, _ := json.Marshal([]string{id, m.BaseCommit, m.CandidateCommit, old,
		m.DatasetSHA256, m.EvaluationDate, m.Mode, original,
		h["old-policy.json"], h["new-policy.json"], h["tests.json"], h["cases.json"]})
	for q, args := range map[string][]any{
		"UPDATE runs SET evaluator_sha256=?,output_sha256=? WHERE id=?":                             {old, original, id},
		"UPDATE run_manifests SET report_json=?,binding_sha256=? WHERE run_id=?":                    {raw, digest(binding), id},
		"UPDATE activation_intents SET evaluator_sha256=?,output_sha256=? WHERE candidate_commit=?": {old, original, m.CandidateCommit},
	} {
		if _, err := a.db.Writer().Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPreSchemeWorkspaceUpgrade(t *testing.T) {
	for _, approved := range []bool{false, true} {
		name := "pending"
		if approved {
			name = "active"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			a, s, stop := workspace(t, dir)
			var run Snapshot
			if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "first", "", 202)), &run); err != nil {
				t.Fatal(err)
			}
			base := "/api/runs/" + run.RunID
			request(t, s, "alice", "GET", base+"/events", "", "", 200)
			c := a.current()
			body, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
			path := base + "/cases/SYN-003"
			var before string
			if approved {
				request(t, s, "alice", "POST", "/api/approve", "approve", string(body), 200)
				request(t, s, "alice", "POST", path+"/clear", "clear", `{"reason":"Checked boundary"}`, 200)
				before = request(t, s, "alice", "GET", path, "", "", 200)
			}
			preSchemeRun(t, a, run.RunID)
			stop()
			a, s, stop = workspace(t, dir)
			defer stop()
			if _, err := impact.LoadManifest(t.Context(), a.db, run.RunID); !errors.Is(err, impact.ErrUnverified) {
				t.Fatal("legacy run available for new approval")
			}
			request(t, s, "alice", "POST", "/api/approve", "again", string(body), 409)
			if !approved {
				request(t, s, "alice", "GET", path, "", "", 409)
				return
			}
			if got := request(t, s, "alice", "GET", path, "", "", 200); got != before {
				t.Fatal("approved decision, evidence or clearance changed")
			}
			request(t, s, "bob", "GET", path, "", "", 404)
			request(t, s, "alice", "GET", "/api/impact", "", "", 200)
			if _, err := a.db.Writer().Exec("UPDATE activation_intents SET evaluator_sha256='changed'"); err != nil {
				t.Fatal(err)
			}
			request(t, s, "alice", "GET", path, "", "", 409)
		})
	}
}
