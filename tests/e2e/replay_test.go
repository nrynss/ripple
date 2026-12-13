// Package e2e exercises the real replay handlers against private temporary stores.
// Run scripts/smoke.sh > replay.json to capture aggregate evidence.
package e2e

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/httpapi"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

const (
	password = "synthetic-reviewer-canary"
	token    = "synthetic-assistant-canary-never-publish"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type workspace struct {
	*testing.T
	srv *httptest.Server
	db  *sqlite.DB
	h   *history.Store
}

func open(t *testing.T, dir string, binary []byte) workspace {
	t.Helper()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	check(t, err)
	t.Cleanup(func() { h.Close() })
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	check(t, err)
	t.Cleanup(func() { db.Close() })
	schemes, err := scheme.Builtin()
	check(t, err)
	selected, err := schemes.Get(scheme.PMJAY)
	check(t, err)
	api, err := httpapi.Open(t.Context(), httpapi.Config{
		Scheme:  selected,
		History: h, DB: db, Directory: filepath.Join(dir, "archive"), Tenant: "isolated", Evaluator: binary, Mode: httpapi.ModeReplay,
		Reviewers: map[string]string{"reviewer": password}, MCPTokens: map[string]string{"reviewer": token},
	})
	check(t, err)
	t.Cleanup(api.Close)
	srv := httptest.NewServer(api.Handler())
	t.Cleanup(srv.Close)
	return workspace{t, srv, db, h}
}

func (w workspace) request(path, key string, body any, status int) []byte {
	w.Helper()
	var buf bytes.Buffer
	if body != nil {
		check(w.T, json.NewEncoder(&buf).Encode(body))
	}
	method := "GET"
	if key != "" {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(w.Context(), method, w.srv.URL+path, &buf)
	check(w.T, err)
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	if path == "/mcp" {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/json, text/event-stream")
	} else {
		req.SetBasicAuth("reviewer", password)
	}
	client := w.srv.Client()
	client.Timeout = 15 * time.Second
	res, err := client.Do(req)
	check(w.T, err)
	defer res.Body.Close()
	if res.StatusCode != status {
		w.Fatalf("%s got %d, want %d", path, res.StatusCode, status)
	}
	raw, err := io.ReadAll(res.Body)
	check(w.T, err)
	return raw
}

func (w workspace) tool(name string, args map[string]string, dst any) {
	w.Helper()
	raw := w.request("/mcp", "mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}}, 200)
	var msg struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}
	check(w.T, json.Unmarshal(raw, &msg))
	if msg.Result.IsError || len(msg.Result.Content) != 1 {
		w.Fatalf("tool %s failed", name)
	}
	var envelope struct {
		Mode   string
		Result json.RawMessage
	}
	check(w.T, json.Unmarshal([]byte(msg.Result.Content[0].Text), &envelope))
	if envelope.Mode != httpapi.ModeReplay {
		w.Fatalf("tool %s lacks provenance", name)
	}
	check(w.T, json.Unmarshal(envelope.Result, dst))
}

func (w workspace) preview() history.ApprovalRequest {
	var source struct {
		Mode      string
		Documents []struct{ SHA256 string }
	}
	check(w.T, json.Unmarshal(w.request("/api/monitor", "refresh", nil, 200), &source))
	docs := source.Documents
	if len(docs) != 1 || source.Mode != httpapi.ModeReplay {
		w.Fatal("expected one replay document")
	}
	var c history.Candidate
	check(w.T, json.Unmarshal(w.request("/api/diff", "", nil, 200), &c))
	if !strings.HasSuffix(c.Branch, docs[0].SHA256) || c.CandidateCommit == "" || c.CandidateCommit == c.BaseCommit {
		w.Fatal("wrong source or candidate")
	}
	var run httpapi.Snapshot
	check(w.T, json.Unmarshal(w.request("/api/runs", "preview", nil, 202), &run))
	stream := string(w.request("/api/runs/"+run.RunID+"/events", "", nil, 200))
	for _, private := range []string{password, token, "SYN-", "date_of_birth", "1954-", "sandbox_id", "previously_eligible", "trace", "raw-output-canary"} {
		if strings.Contains(stream, private) {
			w.Fatal("private data in progress stream")
		}
	}
	if strings.Count(stream, "event: done") != 1 {
		w.Fatal("missing terminal event")
	}
	for line := range strings.SplitSeq(stream, "\n") {
		if !strings.HasPrefix(line, "data: ") || line == "data: {}" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(strings.TrimPrefix(line, "data: ")))
		dec.DisallowUnknownFields()
		var s httpapi.Snapshot
		check(w.T, dec.Decode(&s))
		if s.Mode != "replay" || s.RunID != run.RunID {
			w.Fatal("wrong event provenance")
		}
	}
	return history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit}
}

// Compare every transition by ID, without executing the answer generator.
func verifyKey(t *testing.T, c *policy.Comparison) string {
	key, err := os.ReadFile("../../testdata/cases/answers.json")
	check(t, err)
	var rows []struct {
		ID        string
		Old, New  policy.Verdict
		Group     policy.Group
		Synthetic bool
	}
	check(t, json.Unmarshal(key, &rows))
	index := map[string]policy.Change{}
	for _, v := range c.Changes {
		index[v.ID] = v
	}
	if len(rows) != 200 || len(c.Changes) != len(rows) {
		t.Fatal("unexpected caseload size")
	}
	for _, r := range rows {
		v, ok := index[r.ID]
		if !ok || !r.Synthetic || v.Old.Verdict != r.Old || v.New.Verdict != r.New || v.Group != r.Group {
			t.Fatalf("answer mismatch for %s", r.ID)
		}
		delete(index, r.ID)
	}
	return digest(key)
}

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

type evidence struct {
	Mode           string               `json:"mode"`
	Synthetic      bool                 `json:"synthetic"`
	EvaluationDate string               `json:"evaluation_date"`
	Evaluator      string               `json:"evaluator_sha256"`
	Inputs         map[string]string    `json:"input_sha256"`
	Source         string               `json:"excerpt_sha256"`
	Key            string               `json:"answer_key_sha256"`
	Results        string               `json:"results_sha256"`
	Counts         map[policy.Group]int `json:"counts"`
}

func (w workspace) review(req history.ApprovalRequest, restart bool) evidence {
	m, err := impact.LoadManifest(w.Context(), w.db, req.RunID)
	check(w.T, err)
	if m.Mode != "replay" || m.CandidateCommit != req.CandidateCommit || m.Report.Comparison == nil {
		w.Fatal("unverified replay")
	}
	key := verifyKey(w.T, m.Report.Comparison)
	var preview httpapi.Snapshot
	w.tool("get_impact_preview", map[string]string{}, &preview)
	if preview.RunID != req.RunID || preview.Mode != "replay" || !maps.Equal(preview.Counts, m.Report.Comparison.Counts) {
		w.Fatal("MCP preview disagrees with manifest")
	}
	if !restart {
		w.request("/api/approve", "authorize", req, 200)
	}
	w.request("/api/approve", "authorize", req, 409)
	var summary impact.CaseSummary
	check(w.T, json.Unmarshal(w.request("/api/impact", "", nil, 200), &summary))
	if !maps.Equal(summary.Counts, preview.Counts) || len(summary.Cases) != 200 {
		w.Fatal("HTTP counts differ from preview")
	}
	for _, r := range summary.Cases {
		want := (r.Group == policy.NewlyEligible || r.Group == policy.Unclear) && !(restart && r.ID == "SYN-003")
		if r.Held != want {
			w.Fatalf("incorrect hold on %s", r.ID)
		}
	}
	args := map[string]string{"run_id": req.RunID, "case_id": "SYN-003"}
	var detail struct {
		Case        impact.CaseRow
		NewEvidence map[string]policy.Evidence `json:"new_evidence"`
	}
	w.tool("explain_case", args, &detail)
	clause := detail.NewEvidence["expansion"]
	if detail.Case.ID != "SYN-003" || detail.Case.DecisionID == "" || detail.Case.Held == restart ||
		len(clause.SourceSHA256) != 64 || !strings.HasSuffix(req.Branch, clause.SourceSHA256) || clause.Passage == "" {
		w.Fatal("missing cited case evidence")
	}
	path := "/api/runs/" + req.RunID + "/cases/SYN-003"
	decision := map[string]string{"decision_id": detail.Case.DecisionID}
	if !restart {
		w.request(path+"/outreach", "draft", decision, 409)
		w.request(path+"/clear", "clear", map[string]string{"reason": "Verified synthetic birthday"}, 200)
	}
	args["decision_id"] = detail.Case.DecisionID
	var assistant, draft outreach.Draft
	w.tool("draft_outreach", args, &assistant)
	check(w.T, json.Unmarshal(w.request(path+"/outreach", "draft", decision, 200), &draft))
	if draft.Language != "ml" || draft.Source != "demo/translate" || draft.Text != assistant.Text ||
		!strings.Contains(draft.Text, "SYN-003") || !strings.Contains(draft.Text, "ക") || draft.Digest == "" {
		w.Fatal("inconsistent Malayalam draft")
	}
	decision["digest"] = draft.Digest
	if !restart {
		w.request(path+"/outreach/approve", "review", decision, 200)
	} else if draft.ApprovedAt == "" {
		w.Fatal("lost draft approval")
	}
	w.request(path+"/outreach/approve", "review", decision, 409)
	for query, want := range map[string]int{
		"SELECT count(*) FROM runs":                                  1,
		"SELECT count(*) FROM runs WHERE cleanup_status='destroyed'": 1,
		"SELECT count(*) FROM approvals":                             1,
		"SELECT count(*) FROM decisions":                             400, // 200 prior decisions and 200 reassessments
		"SELECT count(*) FROM case_impacts":                          200,
		"SELECT count(*) FROM outreach_drafts":                       1,
	} {
		var got int
		check(w.T, w.db.Reader().QueryRow(query).Scan(&got))
		if got != want {
			w.Fatalf("%s got %d want %d", query, got, want)
		}
	}
	return evidence{
		Mode: "historical replay", Synthetic: true, EvaluationDate: m.EvaluationDate,
		Evaluator: m.EvaluatorSHA256, Inputs: m.Report.InputSHA256, Source: clause.SourceSHA256,
		Key: key, Results: m.OutputSHA256, Counts: preview.Counts,
	}
}

// Run the standalone CLI with the exact canonical bytes committed in DoltLite.
// The replay provider itself always uses the linked evaluator.
func (w workspace) compareCLI(stage string, req history.ApprovalRequest, ev evidence) {
	c, err := w.h.Candidate(w.Context(), req.Branch)
	check(w.T, err)
	cases, err := ripple.Replay.ReadFile("testdata/cases/cases.json")
	check(w.T, err)
	manifest, err := ripple.Replay.ReadFile("schemes/pmjay/scheme.json")
	check(w.T, err)
	for name, data := range (evalrun.Inputs{evalrun.SchemeFile: manifest, evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: cases}) {
		if digest(data) != ev.Inputs[name] {
			w.Fatal("unexpected input digest")
		}
		check(w.T, os.WriteFile(filepath.Join(stage, name), data, 0600))
	}
	cmd := exec.CommandContext(w.Context(), filepath.Join(stage, impact.EvaluatorFile), "run")
	cmd.Dir = stage
	check(w.T, cmd.Run())
	b, err := os.ReadFile(filepath.Join(stage, evalrun.ResultsFile))
	check(w.T, err)
	if digest(b) != ev.Results {
		w.Fatal("CLI and linked evaluator disagree")
	}
}

func TestReplay(t *testing.T) {
	stage := t.TempDir()
	bin := filepath.Join(stage, impact.EvaluatorFile)
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-o", bin, "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("evaluator build: %v %s", err, b)
	}
	binary, err := os.ReadFile(bin)
	check(t, err)
	var first []byte
	for i := range 2 {
		dir := t.TempDir()
		var preview history.ApprovalRequest
		for _, pass := range []string{"fresh", "reopen"} {
			if !t.Run(fmt.Sprintf("%d/%s", i, pass), func(t *testing.T) {
				w := open(t, dir, binary)
				req := w.preview()
				if pass == "reopen" && req != preview {
					t.Fatal("duplicate run or candidate on restart")
				}
				preview = req
				ev := w.review(req, pass == "reopen")
				w.compareCLI(stage, req, ev)
				raw, err := json.MarshalIndent(ev, "", "  ")
				check(t, err)
				if first == nil {
					first = raw
				} else if !bytes.Equal(first, raw) {
					t.Fatal("replay was not reproducible")
				}
			}) {
				return
			}
		}
	}
	if path := os.Getenv("RIPPLE_SMOKE_MANIFEST"); path != "" {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		check(t, err)
		_, err = f.Write(append(first, '\n'))
		check(t, err)
		check(t, f.Close())
	}
}
