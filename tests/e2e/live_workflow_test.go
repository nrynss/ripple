package e2e

// TestLiveWorkflow exercises the whole provider-backed workflow once, with
// real providers and only synthetic cases and public text:
//
//	historical extraction (live model) -> cited diff (policy history) ->
//	live sandbox preview (twice, for repeatability) -> simulated reviewer approval and
//	activation -> impact apply and case review -> translated draft (live).
//
// The amendment source is the pinned historical PIB excerpt, labelled
// historical everywhere. Extraction from the full live PIB release is
// refused by design (see docs/extraction.md), so no fixture provider stands
// in for a live one: the model, sandbox and translator calls here are real.
// Live PIB polling is exercised afterwards as a separate, distinctly
// labelled track with its own store; it never feeds the amendment.
//
// It only runs on request, through scripts/credentials.py, and never in CI:
//
//	RIPPLE_LIVE_WORKFLOW=1 RIPPLE_LIVE_WORKFLOW_OUT=/tmp/live-workflow.json \
//	  python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
//	  go test -run TestLiveWorkflow ./tests/e2e -v -count=1 -timeout 30m
//
// RIPPLE_LIVE_WORKFLOW_OUT, when set, receives a scrubbed JSON manifest
// (0600): digests, counts, short sandbox IDs and provider call metadata
// only. No keys, prompts, replies, case data beyond synthetic counts, or
// full sandbox IDs are written.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	keelsandbox "github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

// Keep only numeric accounting fields. Provider extensions to usage may
// contain arbitrary text and must never be copied to the manifest.
type lwUsage struct {
	Input  *uint64  `json:"input_tokens,omitempty"`
	Output *uint64  `json:"output_tokens,omitempty"`
	Total  *uint64  `json:"total_tokens,omitempty"`
	Cost   *float64 `json:"cost,omitempty"`
}

func TestWorkflowUsageAllowlist(t *testing.T) {
	var usage lwUsage
	if err := json.Unmarshal([]byte(`{"input_tokens":1,"output_tokens":2,"total_tokens":3,"cost":0,"extra":{"text":"private"}}`), &usage); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(usage)
	if err != nil || string(raw) != `{"input_tokens":1,"output_tokens":2,"total_tokens":3,"cost":0}` {
		t.Fatalf("unexpected usage fields: %s (%v)", raw, err)
	}
}

// lwCall is the sanitized record of one real model request: no key, prompt
// or reply, only a digest prefix of the provider's response ID.
type lwCall struct {
	Stage    string   `json:"stage"`
	At       string   `json:"at"`
	Seconds  float64  `json:"seconds"`
	HTTP     int      `json:"http"`
	Model    string   `json:"model"`
	Response string   `json:"response_id_sha256_prefix"`
	Usage    *lwUsage `json:"usage,omitempty"`
}

// lwModelTransport forwards model requests to the provider and fails the
// test if a prompt holds anything other than public input. Mirrors the
// recorder in internal/agent/live_test.go.
type lwModelTransport struct {
	t     *testing.T
	calls []lwCall
}

type lwPublicInput struct {
	Text              string            `json:"text"`
	Source            string            `json:"source_sha256"`
	Location          string            `json:"location"`
	DemonstrationDate string            `json:"demonstration_date,omitempty"`
	ConfirmedDate     string            `json:"confirmed_date,omitempty"`
	Fields            map[string]string `json:"fields"`
	Baseline          policy.Evidence   `json:"baseline"`
	Repair            string            `json:"repair,omitempty"`
	Draft             *policy.Policy    `json:"draft,omitempty"`
}

func (r *lwModelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	var q struct {
		Model        string `json:"model"`
		Instructions string `json:"instructions"`
		Input        string `json:"input"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		return nil, err
	}
	var in lwPublicInput
	if err := json.Unmarshal([]byte(q.Input), &in); err != nil {
		return nil, err
	}
	key := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	if key == "" || bytes.Contains(body, []byte(key)) || bytes.Contains(body, []byte("SYN-")) {
		r.t.Fatal("live-workflow [extraction]: prompt holds private data")
	}
	// An official release may use these words itself. Nothing else may.
	in.Text = ""
	rest, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	for _, private := range []string{"household", "case_id", "decision", "reviewer"} {
		if bytes.Contains(rest, []byte(private)) || strings.Contains(q.Instructions, private) {
			r.t.Fatal("live-workflow [extraction]: prompt holds private data")
		}
	}
	var stage string
	switch {
	case strings.Contains(q.Instructions, "Is this about"):
		stage = "classification"
	case strings.Contains(q.Instructions, "Produce only an amended"):
		stage = "extraction"
	case strings.Contains(q.Instructions, "Independently check the draft"):
		stage = "review"
	default:
		r.t.Fatal("live-workflow [extraction]: unknown prompt")
	}
	start := time.Now()
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil {
		return nil, err
	}
	res.Body = io.NopCloser(bytes.NewReader(raw))
	var got struct {
		ID    string
		Model string
		Usage *lwUsage
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		got.Usage = nil
	}
	r.calls = append(r.calls, lwCall{
		Stage: stage, At: start.UTC().Format(time.RFC3339),
		Seconds: time.Since(start).Seconds(), HTTP: res.StatusCode,
		Model: got.Model, Response: documents.Digest([]byte(got.ID))[:12], Usage: got.Usage,
	})
	return res, nil
}

// lwCapture records translation request bodies so the test can prove that
// only the public template crossed the provider boundary.
type lwCapture struct {
	bodies [][]byte
}

func (c *lwCapture) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		c.bodies = append(c.bodies, bytes.Clone(body))
	}
	return http.DefaultTransport.RoundTrip(req)
}

type lwStage struct {
	Name       string            `json:"name"`
	Provenance string            `json:"provenance"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	Outputs    map[string]string `json:"outputs,omitempty"`
	Provider   map[string]any    `json:"provider,omitempty"`
	Counts     map[string]int    `json:"counts,omitempty"`
	Detail     map[string]any    `json:"detail,omitempty"`
}

type lwManifest struct {
	Date           string         `json:"date"`
	Stages         []lwStage      `json:"stages"`
	Reconciliation map[string]any `json:"reconciliation,omitempty"`
	Cleanup        map[string]any `json:"cleanup,omitempty"`
}

func lwCheck(t *testing.T, stage string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("live-workflow [%s]: %v", stage, err)
	}
}

func lwAssert(t *testing.T, stage string, cond bool, format string, args ...any) {
	t.Helper()
	if !cond {
		t.Fatalf("live-workflow [%s]: %s", stage, fmt.Sprintf(format, args...))
	}
}

func lwShortID(id string) string {
	if len(id) <= 12 {
		return id[:3] + "…" + id[len(id)-3:]
	}
	if i := strings.Index(id, "_"); i > 0 && i < 10 {
		return id[:i+1] + "…" + id[len(id)-6:]
	}
	return id[:4] + "…" + id[len(id)-6:]
}

func lwCounts(m map[policy.Group]int) map[string]int {
	out := map[string]int{}
	for g, n := range m {
		out[string(g)] = n
	}
	return out
}

// lwLiveCount lists sandboxes created in the last day and counts live ones.
func lwLiveCount(t *testing.T, stage string, p *impact.Sandcovery) int {
	t.Helper()
	records, err := p.Sandboxes(t.Context(), time.Now().Add(-24*time.Hour))
	lwCheck(t, stage, err)
	n := 0
	for _, rec := range records {
		if rec.Live() {
			n++
		}
	}
	return n
}

// lwSandboxRecord returns the provider record for one sandbox, scrubbed to
// lifecycle fields and a shortened ID, mirroring docs/sandbox-evidence.md.
func lwSandboxRecord(t *testing.T, stage string, p *impact.Sandcovery, id string) map[string]any {
	t.Helper()
	records, err := p.Sandboxes(t.Context(), time.Now().Add(-24*time.Hour))
	lwCheck(t, stage, err)
	for _, rec := range records {
		if rec.ID != id {
			continue
		}
		lwAssert(t, stage, rec.Status == "destroyed", "provider did not confirm sandbox destruction")
		out := map[string]any{
			"id_short":   lwShortID(rec.ID),
			"status":     rec.Status,
			"end_reason": rec.EndReason,
			"created_at": rec.CreatedAt.UTC().Format(time.RFC3339),
			"expires_at": rec.ExpiresAt.UTC().Format(time.RFC3339),
		}
		if rec.EndedAt != nil {
			out["ended_at"] = rec.EndedAt.UTC().Format(time.RFC3339)
		}
		return out
	}
	t.Fatalf("live-workflow [%s]: provider record not found", stage)
	return nil
}

// lwVerifyKey reconciles a comparison against the independent answer key,
// by case ID, and returns the first newly eligible and the unclear case.
func lwVerifyKey(t *testing.T, stage string, c *policy.Comparison) (newly, unclear string) {
	t.Helper()
	key, err := os.ReadFile("../../testdata/cases/answers.json")
	lwCheck(t, stage, err)
	var rows []struct {
		ID        string
		Old, New  policy.Verdict
		Group     policy.Group
		Synthetic bool
	}
	lwCheck(t, stage, json.Unmarshal(key, &rows))
	index := map[string]policy.Change{}
	for _, v := range c.Changes {
		index[v.ID] = v
	}
	lwAssert(t, stage, len(rows) == 200 && len(c.Changes) == len(rows), "unexpected caseload size")
	for _, r := range rows {
		v, ok := index[r.ID]
		lwAssert(t, stage, ok && r.Synthetic && v.Old.Verdict == r.Old && v.New.Verdict == r.New && v.Group == r.Group,
			"answer mismatch for %s", r.ID)
		if r.Group == policy.NewlyEligible && newly == "" {
			newly = r.ID
		}
		if r.Group == policy.Unclear {
			unclear = r.ID
		}
		delete(index, r.ID)
	}
	lwAssert(t, stage, len(index) == 0, "comparison holds unknown cases")
	return newly, unclear
}

func lwQuoted(archive documents.Archive, e policy.Evidence) error {
	b, err := archive.Read(e.SourceSHA256)
	if err != nil || !strings.Contains(string(b), e.Passage) {
		return history.ErrPreview
	}
	return nil
}

// The monitor writes a cursor for each release as well as the listing.
// The most recently saved cursor may therefore be a release.
func lwListingDigest(ctx context.Context, db *sql.DB, source monitor.Source) (string, error) {
	var digest string
	err := db.QueryRowContext(ctx,
		`SELECT document_sha256 FROM monitor_state WHERE source_url=? AND document_sha256<>''`,
		monitor.Live+" "+source.Listing()).Scan(&digest)
	return digest, err
}

func TestWorkflowListingDigest(t *testing.T) {
	ctx := t.Context()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "poll.sqlite"))
	lwCheck(t, "store", err)
	defer db.Close()
	source := monitor.PIB
	release, err := source.DocumentURL("2069177")
	lwCheck(t, "release", err)
	for _, row := range []struct{ key, digest string }{
		{monitor.Live + " " + source.Listing(), "listing"},
		{monitor.Live + " " + release, "release"},
		{monitor.Historical + " " + source.Listing(), "historical"},
	} {
		_, err := db.Writer().ExecContext(ctx, `INSERT INTO monitor_state(source_url,document_sha256) VALUES(?,?)`, row.key, row.digest)
		lwCheck(t, "insert", err)
	}
	got, err := lwListingDigest(ctx, db.Reader(), source)
	lwCheck(t, "listing", err)
	if got != "listing" {
		t.Fatalf("unexpected live listing digest: %q", got)
	}
	_, err = db.Writer().ExecContext(ctx, `UPDATE monitor_state SET document_sha256='' WHERE source_url=?`, monitor.Live+" "+source.Listing())
	lwCheck(t, "clear", err)
	if _, err := lwListingDigest(ctx, db.Reader(), source); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing listing digest: %v", err)
	}
}

func TestLiveWorkflow(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_WORKFLOW") != "1" || strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) == "" || strings.TrimSpace(os.Getenv("SANDCOVERY_API_KEY")) == "" {
		t.Skip("set RIPPLE_LIVE_WORKFLOW=1 with OPENCODE_API_KEY and SANDCOVERY_API_KEY to run the live workflow")
	}
	ctx := t.Context()
	mft := &lwManifest{Date: time.Now().UTC().Format(time.RFC3339)}
	outPath := os.Getenv("RIPPLE_LIVE_WORKFLOW_OUT")
	written := false
	writeManifest := func() error {
		if outPath == "" {
			return nil
		}
		data, err := json.MarshalIndent(mft, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(outPath, append(data, '\n'), 0o600); err != nil {
			return err
		}
		written = true
		return nil
	}
	defer func() {
		if !written {
			if err := writeManifest(); err != nil {
				t.Error(err)
			}
		}
	}()
	addStage := func(s lwStage) {
		mft.Stages = append(mft.Stages, s)
		t.Logf("live-workflow stage %s (%s) ok", s.Name, s.Provenance)
	}

	schemes, err := scheme.Builtin()
	lwCheck(t, "scheme", err)
	sch, err := schemes.Get(scheme.PMJAY)
	lwCheck(t, "scheme", err)
	rec, err := sch.Recording()
	lwCheck(t, "scheme", err)

	// Stage a: build the evaluator that the sandbox will run.
	binPath := filepath.Join(t.TempDir(), impact.EvaluatorFile)
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-o", binPath, "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live-workflow [build-evaluator]: %v %s", err, b)
	}
	evaluator, err := os.ReadFile(binPath)
	lwCheck(t, "build-evaluator", err)
	evaluatorDigest := digest(evaluator)
	addStage(lwStage{Name: "build-evaluator", Provenance: "live-sandbox",
		Outputs: map[string]string{"evaluator_sha256": evaluatorDigest}})

	// Historical source: the pinned excerpt through the replay monitor.
	histDir := t.TempDir()
	histDB, err := store.Open(ctx, filepath.Join(histDir, "operations.sqlite"))
	lwCheck(t, "historical-source", err)
	t.Cleanup(func() { histDB.Close() })
	histMon, err := monitor.New(ctx, monitor.Config{
		DB: histDB, Directory: histDir, Replay: true,
		Transport: rec.Transport, Clock: rec.Clock, Source: sch.Source(),
	})
	lwCheck(t, "historical-source", err)
	docs, err := histMon.Refresh(ctx)
	lwCheck(t, "historical-source", err)
	lwAssert(t, "historical-source", len(docs) == 1, "expected one replay document, got %d", len(docs))
	excerptDigest := docs[0].SHA256
	lwAssert(t, "historical-source", excerptDigest == "c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826" &&
		excerptDigest == documents.Digest(rec.Source), "unexpected excerpt digest")

	// Stage b: live extraction from the historical excerpt.
	modelTransport := &lwModelTransport{t: t}
	client := agent.Client{
		Instructions: sch.Instructions(), LiveUseVerified: true,
		APIKey: os.Getenv("OPENCODE_API_KEY"), Transport: modelTransport,
		Archive: documents.Archive(histDir),
	}
	exCtx, cancelExtract := context.WithTimeout(ctx, 20*time.Minute)
	res := client.Extract(exCtx, histMon, excerptDigest, "")
	cancelExtract()
	if res.Status != agent.Reviewed || res.Candidate == nil {
		t.Fatalf("live-workflow [extraction]: status %q stage %q reason %q", res.Status, res.Stage, res.Reason)
	}
	wantRaw, err := ripple.Replay.ReadFile("testdata/rules/new-policy.json")
	lwCheck(t, "extraction", err)
	want, err := policy.Parse(wantRaw)
	lwCheck(t, "extraction", err)
	lwAssert(t, "extraction", reflect.DeepEqual(res.Candidate.Expression, want.Expression) &&
		res.Candidate.EffectiveFrom == want.EffectiveFrom, "rule differs from the reviewed fixture")
	candidateJSON, err := json.Marshal(res.Candidate)
	lwCheck(t, "extraction", err)
	candidateDigest := documents.Digest(candidateJSON)
	addStage(lwStage{
		Name: "extraction", Provenance: "historical",
		Inputs:  map[string]string{"excerpt_sha256": excerptDigest},
		Outputs: map[string]string{"candidate_policy_sha256": candidateDigest},
		Provider: map[string]any{
			"model": agent.Model,
			"calls": modelTransport.calls,
		},
		Detail: map[string]any{"source": "pinned historical excerpt", "model_call": "live"},
	})

	// Stage c: commit the candidate beside the baseline.
	hist, err := history.Open(ctx, filepath.Join(t.TempDir(), "policy.doltlite"))
	lwCheck(t, "candidate-commit", err)
	t.Cleanup(func() { hist.Close() })
	hist.Trust(sch.ID, sch.SuiteSHA256)
	base, err := hist.Seed(ctx, sch.ID, sch.Baseline)
	lwCheck(t, "candidate-commit", err)
	cand, err := hist.Propose(ctx, sch.ID, base, excerptDigest, *res.Candidate, sch.Tests)
	lwCheck(t, "candidate-commit", err)
	lwAssert(t, "candidate-commit", digest(cand.NewPolicy) == candidateDigest, "committed policy digest differs from extraction")
	addStage(lwStage{
		Name: "candidate-commit", Provenance: "historical",
		Inputs:  map[string]string{"excerpt_sha256": excerptDigest, "candidate_policy_sha256": candidateDigest},
		Outputs: map[string]string{"base_commit": cand.BaseCommit, "candidate_commit": cand.CandidateCommit},
	})

	inputs := evalrun.Inputs{
		evalrun.SchemeFile: sch.Manifest, evalrun.OldPolicyFile: cand.OldPolicy,
		evalrun.NewPolicyFile: cand.NewPolicy, evalrun.TestsFile: cand.Tests,
		evalrun.CasesFile: sch.Cases,
	}
	pins := map[string]string{impact.EvaluatorFile: evaluatorDigest}
	for name, data := range inputs {
		pins[name] = digest(data)
	}
	workload := func(id string) impact.Workload {
		return impact.Workload{
			ID: id, BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
			Evaluator: evaluator, Inputs: inputs, SHA256: pins,
		}
	}

	opsDB, err := store.Open(ctx, filepath.Join(t.TempDir(), "operations.sqlite"))
	lwCheck(t, "sandbox-preflight", err)
	t.Cleanup(func() { opsDB.Close() })
	provider, err := impact.NewSandcoveryProvider(sandcovery.Config{APIKey: os.Getenv("SANDCOVERY_API_KEY")})
	lwCheck(t, "sandbox-preflight", err)
	var created []string
	t.Cleanup(func() {
		for _, id := range created {
			cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			exists, err := provider.Inspect(cctx, id)
			if err != nil && !errors.Is(err, keelsandbox.ErrNotFound) {
				t.Errorf("live-workflow [cleanup]: inspect sandbox: %v", err)
			}
			if exists {
				if err := provider.Destroy(cctx, id); err != nil {
					t.Errorf("live-workflow [cleanup]: destroy sandbox: %v", err)
				}
			}
			cancel()
		}
	})
	runner := &impact.Runner{DB: opsDB, Provider: provider}
	if n := lwLiveCount(t, "sandbox-preflight", provider); n != 0 {
		t.Fatalf("live-workflow [sandbox-preflight]: %d sandboxes are already running", n)
	}

	runOnce := func(stage, id string) (impact.Workload, impact.Execution, impact.Manifest) {
		w := workload(id)
		rctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		execRes, err := runner.Run(rctx, w, nil)
		if execRes.SandboxID != "" {
			created = append(created, execRes.SandboxID)
		}
		if err != nil || execRes.CleanupErr != nil || execRes.Status != "collected" {
			t.Fatalf("live-workflow [%s]: status %q cleanup_failed %t: %v", stage, execRes.Status, execRes.CleanupErr != nil, err)
		}
		m, err := runner.Verify(rctx, w, execRes)
		lwCheck(t, stage, err)
		return w, execRes, m
	}
	verifyCounts := func(stage string, m impact.Manifest) (newly, unclear string) {
		lwAssert(t, stage, m.Report.Comparison != nil, "missing comparison")
		counts := m.Report.Comparison.Counts
		lwAssert(t, stage, counts[policy.NewlyEligible] == 50 && counts[policy.Unchanged] == 149 &&
			counts[policy.Unclear] == 1 && counts[policy.LosingEligibility] == 0,
			"counts are %v, want 50 newly eligible, 149 unchanged, one unclear, zero losses", lwCounts(counts))
		return lwVerifyKey(t, stage, m.Report.Comparison)
	}

	// Stage d: live sandbox preview, run twice for repeatability.
	stamp := time.Now().UTC().Format("20060102T150405")
	run1ID := "live-workflow-" + stamp + "-1"
	w1, exec1, m1 := runOnce("sandbox-run-1", run1ID)
	newlyID, unclearID := verifyCounts("sandbox-run-1", m1)
	lwAssert(t, "sandbox-run-1", digest(exec1.Artifact) == m1.OutputSHA256, "artifact digest differs from manifest output")
	record1 := lwSandboxRecord(t, "sandbox-run-1", provider, exec1.SandboxID)
	addStage(lwStage{
		Name: "sandbox-run-1", Provenance: "live-sandbox",
		Inputs: pins, Outputs: map[string]string{"results_sha256": m1.OutputSHA256},
		Provider: record1, Counts: lwCounts(m1.Report.Comparison.Counts),
		Detail: map[string]any{"run_id": run1ID},
	})

	run2ID := "live-workflow-" + stamp + "-2"
	_, exec2, m2 := runOnce("sandbox-run-2", run2ID)
	verifyCounts("sandbox-run-2", m2)
	lwAssert(t, "sandbox-repeatability", m2.OutputSHA256 == m1.OutputSHA256 &&
		digest(exec2.Artifact) == digest(exec1.Artifact), "second run differs from the first")
	record2 := lwSandboxRecord(t, "sandbox-run-2", provider, exec2.SandboxID)
	addStage(lwStage{
		Name: "sandbox-repeatability", Provenance: "live-sandbox",
		Inputs: pins, Outputs: map[string]string{"results_sha256": m2.OutputSHA256},
		Provider: record2, Counts: lwCounts(m2.Report.Comparison.Counts),
		Detail: map[string]any{"run_id": run2ID, "matches_run_1": true},
	})
	mft.Reconciliation = map[string]any{
		"cases": 200, "counts": lwCounts(m1.Report.Comparison.Counts),
		"answer_key_sha256": digest(mustRead(t, "sandbox-run-1", "../../testdata/cases/answers.json")),
		"results_sha256":    m1.OutputSHA256, "repeat_results_sha256": m2.OutputSHA256,
		"repeatability": "identical",
	}

	// Stage e: stale approval refused, then approval and activation.
	archive := documents.Archive(histDir)
	for _, source := range sch.Evidence {
		if _, err := archive.Put(source); err != nil {
			lwCheck(t, "approval", err)
		}
	}
	activator := &history.Activator{
		History: hist, DB: opsDB, Now: time.Now,
		Inputs: func(context.Context) (history.Pins, error) {
			return history.Pins{
				EvaluatorSHA256: evaluatorDigest, DatasetSHA256: digest(sch.Cases),
				EvaluationDate: sch.EvaluationDate, Mode: "live",
				SchemeSHA256: digest(sch.Manifest),
			}, nil
		},
		VerifyEvidence: func(_ context.Context, e policy.Evidence) error {
			if sch.Established(e) {
				return lwQuoted(archive, e)
			}
			if e != res.Candidate.Evidence["expansion"] {
				return history.ErrPreview
			}
			return lwQuoted(archive, e)
		},
	}
	lwCheck(t, "approval", activator.ReconcileScheme(ctx, sch.ID))
	reviewer := history.Reviewer{ID: "live-workflow", Human: true, Authenticated: true}
	activeBefore, _ := activator.Active(ctx, sch.ID)
	staleReq := history.ApprovalRequest{
		RunID: run1ID + "-stale", Branch: cand.Branch,
		BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
	}
	if _, err := activator.Approve(ctx, reviewer, staleReq); err == nil {
		t.Fatal("live-workflow [stale-approval]: stale approval was accepted")
	} else {
		lwAssert(t, "stale-approval", errors.Is(err, impact.ErrUnverified),
			"stale approval refused for %v, want ErrUnverified (no matching verified manifest)", err)
		t.Logf("live-workflow stale approval refused: %v", err)
	}
	activeAfterStale, _ := activator.Active(ctx, sch.ID)
	lwAssert(t, "stale-approval", activeAfterStale == activeBefore, "active pointer moved on a stale approval")

	req := history.ApprovalRequest{
		RunID: run1ID, Branch: cand.Branch,
		BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
	}
	approval, err := activator.Approve(ctx, reviewer, req)
	lwCheck(t, "approval", err)
	lwAssert(t, "approval", approval.Status == "active", "approval status %q, want active", approval.Status)
	activeAfter, err := activator.Active(ctx, sch.ID)
	lwCheck(t, "approval", err)
	lwAssert(t, "approval", activeAfter == cand.CandidateCommit, "active pointer is not the candidate")
	addStage(lwStage{
		Name: "approval", Provenance: "live-sandbox",
		Inputs: map[string]string{
			"evaluator_sha256": evaluatorDigest, "dataset_sha256": digest(sch.Cases),
			"scheme_sha256": digest(sch.Manifest), "results_sha256": m1.OutputSHA256,
		},
		Outputs: map[string]string{
			"base_commit": cand.BaseCommit, "candidate_commit": cand.CandidateCommit,
			"merged_commit": approval.MergedCommit,
		},
		Detail: map[string]any{
			"run_id": run1ID, "status": approval.Status, "mode": "live",
			"evaluation_date":        sch.EvaluationDate,
			"stale_approval_refused": true, "active_after_stale_unchanged": true,
		},
	})

	// Stage f: impact apply and case review.
	lwCheck(t, "impact-apply", impact.Apply(ctx, opsDB, sch.ID, w1))
	summary, err := impact.Summary(ctx, opsDB, run1ID)
	lwCheck(t, "case-review", err)
	holds := 0
	for _, c := range summary.Cases {
		if c.Held {
			holds++
		}
	}
	lwAssert(t, "case-review", len(summary.Cases) == 200 && holds == 51,
		"got %d cases and %d holds, want 200 and 51", len(summary.Cases), holds)
	lwAssert(t, "case-review", summary.Counts[policy.NewlyEligible] == 50 && summary.Counts[policy.Unchanged] == 149 &&
		summary.Counts[policy.Unclear] == 1 && summary.Counts[policy.LosingEligibility] == 0,
		"summary counts are %v", lwCounts(summary.Counts))
	explNew, err := impact.Explain(ctx, opsDB, run1ID, newlyID)
	lwCheck(t, "case-review", err)
	lwAssert(t, "case-review", explNew.Group == policy.NewlyEligible && explNew.Held, "newly eligible case is not held")
	lwAssert(t, "case-review", explNew.HoldReason == "Previous exclusion requires review under the expansion",
		"newly eligible hold reason %q", explNew.HoldReason)
	explUnclear, err := impact.Explain(ctx, opsDB, run1ID, unclearID)
	lwCheck(t, "case-review", err)
	lwAssert(t, "case-review", explUnclear.Group == policy.Unclear && explUnclear.Held, "unclear case is not held")
	lwAssert(t, "case-review", explUnclear.HoldReason == "Missing facts require a human decision",
		"unclear hold reason %q", explUnclear.HoldReason)
	newJSON, err := json.Marshal(explNew)
	lwCheck(t, "case-review", err)
	unclearJSON, err := json.Marshal(explUnclear)
	lwCheck(t, "case-review", err)
	addStage(lwStage{
		Name: "impact-apply", Provenance: "live-sandbox",
		Inputs: map[string]string{"results_sha256": m1.OutputSHA256},
		Outputs: map[string]string{
			"explanation_newly_eligible_sha256": digest(newJSON),
			"explanation_unclear_sha256":        digest(unclearJSON),
		},
		Counts: lwCounts(summary.Counts),
		Detail: map[string]any{
			"cases": len(summary.Cases), "holds": holds,
			"hold_reasons": map[string]string{
				"newly_eligible": explNew.HoldReason,
				"unclear":        explUnclear.HoldReason,
			},
		},
	})

	// Stage g: translated draft over a live call, then local approval.
	lwCheck(t, "translated-draft", outreach.Init(ctx, opsDB))
	lwCheck(t, "translated-draft", impact.ClearHold(ctx, opsDB, run1ID, newlyID, "live-workflow", "synthetic live verification"))
	var caseRows []struct {
		ID  string `json:"id"`
		DOB string `json:"date_of_birth"`
	}
	lwCheck(t, "translated-draft", json.Unmarshal(sch.Cases, &caseRows))
	capture := &lwCapture{}
	tr := outreach.Live(sch.Templates, capture)
	origCall := tr.Call
	var translated string
	calls := 0
	tr.Call = func(cctx context.Context, p discovery.Provider, english, lang string) (string, error) {
		calls++
		text, err := origCall(cctx, p, english, lang)
		if err == nil {
			translated = text
		}
		return text, err
	}
	draft, err := outreach.Review(ctx, opsDB, tr, run1ID, newlyID, explNew.DecisionID, nil)
	lwCheck(t, "translated-draft", err)
	slot := "{{case_id}}"
	lwAssert(t, "translated-draft", calls == 1 && strings.Count(translated, slot) == 1 && !strings.Contains(translated, newlyID),
		"provider template does not hold exactly one unfilled slot")
	lwAssert(t, "translated-draft", draft.Language == "ml" && draft.Source == "faceabot-translate/translate_text" &&
		draft.Source != discovery.ManualTranslation, "draft source is %q, language %q", draft.Source, draft.Language)
	lwAssert(t, "translated-draft", draft.Text == strings.Replace(translated, slot, newlyID, 1) &&
		strings.Count(draft.Text, newlyID) == 1, "local substitution is not exact")
	sawSlot := false
	for _, body := range capture.bodies {
		lwAssert(t, "translated-draft", !bytes.Contains(body, []byte("SYN-")), "provider request holds a case ID")
		for _, row := range caseRows {
			lwAssert(t, "translated-draft", row.DOB == "" || !bytes.Contains(body, []byte(row.DOB)), "provider request holds a date of birth")
		}
		if bytes.Contains(body, []byte(slot)) {
			sawSlot = true
		}
	}
	lwAssert(t, "translated-draft", sawSlot, "no provider request held the public template slot")
	approved, err := outreach.Review(ctx, opsDB, tr, run1ID, newlyID, explNew.DecisionID,
		&outreach.Approval{Digest: draft.Digest, Reviewer: "live-workflow"})
	lwCheck(t, "translated-draft", err)
	lwAssert(t, "translated-draft", approved.ApprovedBy == "live-workflow" && approved.ApprovedAt != "" &&
		approved.Digest == draft.Digest && approved.Text == draft.Text, "approved draft differs from the reviewed draft")
	bodyDigests := make([]string, len(capture.bodies))
	for i, body := range capture.bodies {
		bodyDigests[i] = digest(body)
	}
	addStage(lwStage{
		Name: "translated-draft", Provenance: "live-translation",
		Inputs: map[string]string{
			"english_template_sha256":     digest([]byte(sch.Templates.Text["en"])),
			"provider_template_sha256":    digest([]byte(translated)),
			"reviewed_ml_template_sha256": digest([]byte(sch.Templates.Text["ml"])),
		},
		Outputs: map[string]string{
			"draft_sha256":      draft.Digest,
			"draft_text_sha256": digest([]byte(draft.Text)),
		},
		Provider: map[string]any{"source": draft.Source, "language": draft.Language},
		Detail: map[string]any{
			"request_bodies":                   len(capture.bodies),
			"request_body_sha256s":             bodyDigests,
			"provider_template_is_reviewed_ml": translated == sch.Templates.Text["ml"],
			"case_id_filled_locally":           true,
			"approved_by":                      approved.ApprovedBy,
		},
	})

	// Stage h: live polling as a separate track. Its records stay in their
	// own store and never feed the historical amendment above.
	pollDir := t.TempDir()
	pollDB, err := store.Open(ctx, filepath.Join(pollDir, "operations.sqlite"))
	lwCheck(t, "live-polling", err)
	t.Cleanup(func() { pollDB.Close() })
	pollMon, err := monitor.New(ctx, monitor.Config{
		DB: pollDB, Directory: pollDir, Source: sch.Source(),
		Limits: monitor.Limits{Deadline: 2 * time.Minute, Releases: 1, Pause: time.Second},
	})
	lwCheck(t, "live-polling", err)
	pollCtx, cancelPoll := context.WithTimeout(ctx, 5*time.Minute)
	defer cancelPoll()
	var changes []monitor.Document
	var pollErr error
	for attempt := 0; attempt < 2; attempt++ {
		changes, pollErr = pollMon.Refresh(pollCtx)
		if pollErr == nil {
			break
		}
		t.Logf("live-workflow [live-polling] attempt %d: %v", attempt+1, pollErr)
		if attempt == 0 {
			select {
			case <-time.After(15 * time.Second):
			case <-pollCtx.Done():
			}
		}
	}
	if pollErr != nil {
		t.Fatalf("live-workflow [live-polling]: %v", pollErr)
	}
	last, err := pollMon.LastCheck(ctx)
	lwCheck(t, "live-polling", err)
	lwAssert(t, "live-polling", last != nil && !last.SucceededAt.IsZero(), "listing was not read")
	lwAssert(t, "live-polling", last.Outcome == monitor.OK, "listing outcome %q, want ok", last.Outcome)
	listingDigest, err := lwListingDigest(ctx, pollDB.Reader(), sch.Source())
	lwCheck(t, "live-polling", err)
	addStage(lwStage{
		Name: "live-polling", Provenance: "live-polling",
		Outputs: map[string]string{"listing_sha256": listingDigest},
		Detail: map[string]any{
			"note":             "live listing check, separate from the historical amendment source",
			"outcome":          last.Outcome,
			"listed":           last.Listed,
			"found":            last.Found,
			"failed":           last.Failed,
			"remaining":        last.Remaining,
			"started_at":       last.StartedAt.UTC().Format(time.RFC3339),
			"finished_at":      last.FinishedAt.UTC().Format(time.RFC3339),
			"succeeded_at":     last.SucceededAt.UTC().Format(time.RFC3339),
			"changes_returned": len(changes),
		},
	})

	// Stage i: cleanup verification.
	cleanup := map[string]any{}
	for _, id := range []string{run1ID, run2ID} {
		var status, cleanupStatus string
		err := opsDB.Reader().QueryRowContext(ctx,
			`SELECT status,cleanup_status FROM runs WHERE id=?`, id).Scan(&status, &cleanupStatus)
		lwCheck(t, "cleanup", err)
		lwAssert(t, "cleanup", status == "verified" && cleanupStatus == "destroyed",
			"run %s is %s/%s", id, status, cleanupStatus)
		cleanup[id] = map[string]string{"status": status, "cleanup_status": cleanupStatus}
	}
	stillRunning := lwLiveCount(t, "cleanup", provider)
	lwAssert(t, "cleanup", stillRunning == 0, "%d sandboxes still running", stillRunning)
	cleanup["still_running"] = stillRunning
	cleanup["provider_records"] = map[string]any{
		lwShortID(exec1.SandboxID): record1, lwShortID(exec2.SandboxID): record2,
	}
	mft.Cleanup = cleanup
	addStage(lwStage{
		Name: "cleanup", Provenance: "live-sandbox",
		Outputs: map[string]string{"results_sha256": m1.OutputSHA256},
		Detail:  cleanup,
	})

	lwCheck(t, "manifest", writeManifest())
	t.Logf("live-workflow complete: counts %v holds %d results %s draft %s",
		lwCounts(m1.Report.Comparison.Counts), holds, m1.OutputSHA256, draft.Digest)
}

func mustRead(t *testing.T, stage, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	lwCheck(t, stage, err)
	return b
}
