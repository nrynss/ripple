package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/httpapi"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
)

// T9.8 extensibility proof: a third, fictional scheme is onboarded with
// data files plus a test-only adapter, through the same replay workspace,
// evaluator and approval paths as PM-JAY and Ireland. Nothing here is
// registered in scheme.Builtin or embedded in the production binary.

const (
	fictionalDir       = "tests/e2e/testdata/fictional"
	fictionalManifest  = fictionalDir + "/scheme.json"
	fictionalReleaseID = "9990001"
	// fictionalReleaseDigest pins release.html in this bundle.
	fictionalReleaseDigest = "1449087b7afce2994015468db0cbba27180eb036723ce4ee720286b2ad8450ff"
)

var fictionalPublished = time.Date(2026, 1, 1, 9, 0, 0, 0, time.FixedZone("IST", 19800))

// fictionalAdapter is the test-only source adapter for the ferry scheme.
// It reuses the supported PIB-shaped source format, so the monitor and
// agent need no scheme-specific code. clock is nil in the replay path and
// may be injected by the transport-gate unit test.
type fictionalAdapter struct {
	clock func() time.Time
}

func (fictionalAdapter) Source() monitor.Source { return monitor.PIB }

func (fictionalAdapter) Instructions(baseline policy.Policy, fields map[string]string) agent.Instructions {
	return agent.Instructions{
		Programme: "Ferry Discount",
		Topic:     "expanding free ferry travel to people aged 65 and above",
		Fields:    fields,
		Baseline:  baseline,
		Source:    monitor.PIB,
		Recorded: map[string]agent.Recorded{fictionalReleaseDigest: {
			Location: " — announcement paragraph", Date: "2026-01-01",
		}},
	}
}

func (a fictionalAdapter) Recording(files fs.FS) (scheme.Recording, error) {
	release, err := fs.ReadFile(files, fictionalDir+"/release.html")
	if err != nil {
		return scheme.Recording{}, err
	}
	if documents.Digest(release) != fictionalReleaseDigest {
		return scheme.Recording{}, fs.ErrInvalid
	}
	listing, err := fs.ReadFile(files, fictionalDir+"/listing.html")
	if err != nil {
		return scheme.Recording{}, err
	}
	rule, err := fs.ReadFile(files, fictionalDir+"/new-policy.json")
	if err != nil {
		return scheme.Recording{}, err
	}
	document, err := monitor.PIB.DocumentURL(fictionalReleaseID)
	if err != nil {
		return scheme.Recording{}, err
	}
	clock := func() time.Time { return time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC) }
	if a.clock != nil {
		clock = a.clock
	}
	transport := &fictionalTransport{
		listingURL: monitor.PIB.Listing(), listing: listing,
		documentURL: document, release: release, clock: clock,
	}
	return scheme.Recording{Source: release, Rule: rule, Transport: transport, Clock: clock}, nil
}

// fictionalTransport serves the PIB-shaped listing and release from the
// bundle. Before the release's published instant the listing is empty,
// mirroring monitor.PMJAYReplay. It is a plain round tripper (not a
// monitor replayTransport), so monitor.New accepts it under Replay:true
// without source-match enforcement.
type fictionalTransport struct {
	listingURL, documentURL string
	listing, release        []byte
	clock                   func() time.Time
}

func (t *fictionalTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var data []byte
	switch req.URL.String() {
	case t.listingURL:
		if t.clock().Before(fictionalPublished) {
			return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: http.NoBody, Request: req}, nil
		}
		data = t.listing
	case t.documentURL:
		data = t.release
	default:
		return nil, errors.New("unknown fictional replay destination")
	}
	return &http.Response{
		StatusCode: http.StatusOK, Header: make(http.Header),
		Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data)), Request: req,
	}, nil
}

// fictionalFiles copies the on-disk bundle into an in-memory FS keyed by
// repository-root-relative paths, as scheme.Load expects.
func fictionalFiles(t *testing.T) fstest.MapFS {
	t.Helper()
	files := fstest.MapFS{}
	entries, err := os.ReadDir("testdata/fictional")
	check(t, err)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join("testdata", "fictional", entry.Name()))
		check(t, err)
		files[fictionalDir+"/"+entry.Name()] = &fstest.MapFile{Data: data}
	}
	return files
}

func loadFictional(t *testing.T, files fstest.MapFS) scheme.Scheme {
	t.Helper()
	s, err := scheme.Load(files, fictionalManifest, fictionalAdapter{})
	check(t, err)
	if s.ID != "ferry" {
		t.Fatalf("loaded scheme %q, want ferry", s.ID)
	}
	return s
}

// ferryRegistry registers the fictional scheme beside PM-JAY without
// touching scheme.Builtin: the workspace-facing registry is just data.
func ferryRegistry(t *testing.T) (scheme.Registry, scheme.Scheme, scheme.Scheme) {
	t.Helper()
	builtin, err := scheme.Builtin()
	check(t, err)
	pmjayScheme, err := builtin.Get(scheme.PMJAY)
	check(t, err)
	ferryScheme := loadFictional(t, fictionalFiles(t))
	registry, err := scheme.NewRegistry(pmjayScheme, ferryScheme)
	check(t, err)
	return registry, pmjayScheme, ferryScheme
}

type ferryAnswer struct {
	ID        string         `json:"id"`
	Synthetic bool           `json:"synthetic"`
	Old       policy.Verdict `json:"old"`
	New       policy.Verdict `json:"new"`
	Group     policy.Group   `json:"group"`
}

func ferryAnswers(t *testing.T) (map[string]ferryAnswer, map[policy.Group]int) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "fictional", "answers.json"))
	check(t, err)
	var rows []ferryAnswer
	check(t, json.Unmarshal(data, &rows))
	byID := map[string]ferryAnswer{}
	counts := map[policy.Group]int{}
	for _, row := range rows {
		if !row.Synthetic {
			t.Fatalf("answer %s is not synthetic", row.ID)
		}
		if _, dup := byID[row.ID]; dup {
			t.Fatalf("duplicate answer %s", row.ID)
		}
		byID[row.ID] = row
		counts[row.Group]++
	}
	return byID, counts
}

// extWorkspace is a replay workspace over a caller-owned directory, so a
// test can close and reopen it over the same stores.
type extWorkspace struct {
	srv *httptest.Server
	api *httpapi.API
	db  *sqlite.DB
	h   *history.Store
}

func openExt(t *testing.T, dir string, registry scheme.Registry, initial scheme.Scheme) *extWorkspace {
	t.Helper()
	h, err := history.Open(t.Context(), filepath.Join(dir, "policy.doltlite"))
	check(t, err)
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	check(t, err)
	api, err := httpapi.Open(t.Context(), httpapi.Config{
		Scheme: initial, Schemes: registry, DB: db, History: h,
		Directory: filepath.Join(dir, "docs"), Tenant: "tenant",
		Reviewers: map[string]string{"alice": password},
		Evaluator: []byte("offline-fixture"), Mode: httpapi.ModeReplay,
	})
	if err != nil {
		db.Close()
		h.Close()
		t.Fatal(err)
	}
	return &extWorkspace{srv: httptest.NewServer(api.Handler()), api: api, db: db, h: h}
}

func (w *extWorkspace) close() {
	w.srv.Close()
	w.api.Close()
	w.db.Close()
	w.h.Close()
}

func (w *extWorkspace) do(t *testing.T, method, path, key, body string, want int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, w.srv.URL+path, strings.NewReader(body))
	check(t, err)
	req.SetBasicAuth("alice", password)
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("Content-Type", "application/json")
	res, err := w.srv.Client().Do(req)
	check(t, err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	check(t, err)
	if res.StatusCode != want {
		t.Fatalf("%s %s got %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	return raw
}

func (w *extWorkspace) json(t *testing.T, method, path, key, body string, want int, dst any) {
	t.Helper()
	check(t, json.Unmarshal(w.do(t, method, path, key, body, want), dst))
}

type extSchemeInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Jurisdiction   string `json:"jurisdiction"`
	EvaluationDate string `json:"evaluation_date"`
}

type extWorkspaceView struct {
	Mode           string          `json:"mode"`
	Scheme         string          `json:"scheme"`
	Name           string          `json:"name"`
	Jurisdiction   string          `json:"jurisdiction"`
	EvaluationDate string          `json:"evaluation_date"`
	Schemes        []extSchemeInfo `json:"schemes"`
	Amendment      bool            `json:"amendment"`
	Approved       bool            `json:"approved"`
}

type extReview struct {
	Candidate history.Candidate `json:"candidate"`
	Status    string            `json:"status"`
	Latest    string            `json:"latest"`
}

type extImpact struct {
	RunID  string               `json:"run_id"`
	Active bool                 `json:"active"`
	Counts map[policy.Group]int `json:"counts"`
	Cases  []impact.CaseRow     `json:"cases"`
}

type extCaseDetail struct {
	RunID string `json:"run_id"`
	impact.Explanation
}

func (w *extWorkspace) view(t *testing.T) extWorkspaceView {
	t.Helper()
	var v extWorkspaceView
	w.json(t, "GET", "/api/workspace", "", "", 200, &v)
	return v
}

func (w *extWorkspace) review(t *testing.T) extReview {
	t.Helper()
	var state extReview
	w.json(t, "GET", "/api/review", "", "", 200, &state)
	return state
}

func (w *extWorkspace) switchTo(t *testing.T, id string) {
	t.Helper()
	var v extWorkspaceView
	w.json(t, "POST", "/api/scheme", "switch-"+id, `{"scheme":"`+id+`"}`, 200, &v)
	if v.Scheme != id {
		t.Fatalf("switch view %+v, want %s", v, id)
	}
}

func (w *extWorkspace) preview(t *testing.T, key string) httpapi.Snapshot {
	t.Helper()
	var run httpapi.Snapshot
	w.json(t, "POST", "/api/runs", key, "", 202, &run)
	if run.RunID == "" {
		t.Fatal("preview returned no run")
	}
	w.do(t, "GET", "/api/runs/"+run.RunID+"/events", "", "", 200)
	var done httpapi.Snapshot
	w.json(t, "GET", "/api/runs/"+run.RunID+"/snapshot", "", "", 200, &done)
	if done.Status != "done" || done.RunID != run.RunID {
		t.Fatalf("preview snapshot %+v", done)
	}
	return done
}

func (w *extWorkspace) caseDetail(t *testing.T, runID, caseID string) extCaseDetail {
	t.Helper()
	var detail extCaseDetail
	w.json(t, "GET", fmt.Sprintf("/api/runs/%s/cases/%s", runID, caseID), "", "", 200, &detail)
	return detail
}

func approveFerry(t *testing.T, w *extWorkspace, runID string, candidate history.Candidate) string {
	t.Helper()
	body, err := json.Marshal(history.ApprovalRequest{
		RunID: runID, Branch: candidate.Branch,
		BaseCommit: candidate.BaseCommit, CandidateCommit: candidate.CandidateCommit,
	})
	check(t, err)
	var approval struct {
		Status string `json:"status"`
	}
	w.json(t, "POST", "/api/approve", "accept", string(body), 200, &approval)
	return approval.Status
}

// The fictional scheme runs the whole replay path: drafted candidate from
// the PIB-shaped release, preview, impact against its own answers,
// approval, a switch to PM-JAY and back over the overlapping SYN-001 ID,
// and a restart that preserves candidate and approval.
func TestExtensibilityFictionalReplay(t *testing.T) {
	registry, _, ferryScheme := ferryRegistry(t)
	answers, wantCounts := ferryAnswers(t)
	if len(answers) != 24 {
		t.Fatalf("got %d fictional answers, want 24", len(answers))
	}
	dir := t.TempDir()
	w := openExt(t, dir, registry, ferryScheme)

	view := w.view(t)
	if view.Scheme != "ferry" || view.Name != "Ferry Discount (fictional)" || view.Jurisdiction != "XX" || view.EvaluationDate != "2026-01-01" || !view.Amendment {
		t.Fatalf("ferry workspace %+v", view)
	}
	if len(view.Schemes) != 2 || view.Schemes[0].ID != "ferry" || view.Schemes[0].EvaluationDate != "2026-01-01" ||
		view.Schemes[1].ID != scheme.PMJAY || view.Schemes[1].Jurisdiction != "IN" {
		t.Fatalf("scheme list %+v", view.Schemes)
	}

	recording, err := ferryScheme.Recording()
	check(t, err)
	state := w.review(t)
	candidate := state.Candidate
	if candidate.Scheme != "ferry" || state.Status != "pending" {
		t.Fatalf("ferry candidate %+v status %q", candidate, state.Status)
	}
	reviewed, err := policy.Parse(recording.Rule)
	check(t, err)
	proposed, err := policy.Parse(candidate.NewPolicy)
	check(t, err)
	if proposed.Version != "ferry-senior-expansion" || proposed.EffectiveFrom != "2026-01-01" {
		t.Fatalf("candidate is not the fictional released rule: %+v", proposed)
	}
	if !reflect.DeepEqual(proposed, reviewed) {
		t.Fatal("candidate amendment differs from the reviewed fictional rule")
	}
	baseline, err := policy.Parse(candidate.OldPolicy)
	check(t, err)
	if !reflect.DeepEqual(baseline, ferryScheme.Baseline) {
		t.Fatal("candidate baseline differs from the fictional baseline")
	}

	run := w.preview(t, "ferry-preview")
	if run.Scheme != "ferry" {
		t.Fatalf("preview scheme %q", run.Scheme)
	}
	for group, want := range wantCounts {
		if run.Counts[group] != want {
			t.Fatalf("preview counts %v, want %v from answers", run.Counts, wantCounts)
		}
	}

	// The impact summary joins every fictional case to its hand-labelled
	// answer, including SYN-001, whose ferry verdicts differ from PM-JAY's.
	// impact.CaseRow carries only the group per case, so this loop pins the
	// group only; the full old/new/group pinning for every ferry case is in
	// TestExtensibilityStagedBinary, plus the SYN-001 detail just below.
	var summary extImpact
	w.json(t, "GET", "/api/impact", "", "", 200, &summary)
	if summary.RunID != run.RunID || len(summary.Cases) != len(answers) {
		t.Fatalf("impact %+v", summary)
	}
	for _, row := range summary.Cases {
		want, ok := answers[row.ID]
		if !ok || row.Group != want.Group {
			t.Fatalf("impact case %s group %q, want %+v", row.ID, row.Group, want)
		}
	}
	detail := w.caseDetail(t, run.RunID, "SYN-001")
	if detail.Old.Verdict != policy.Ineligible || detail.New.Verdict != policy.Eligible || detail.Group != policy.NewlyEligible {
		t.Fatalf("ferry SYN-001 got %s/%s %s, want ineligible/eligible newly_eligible", detail.Old.Verdict, detail.New.Verdict, detail.Group)
	}

	if status := approveFerry(t, w, run.RunID, candidate); status != "active" {
		t.Fatalf("ferry approval status %q, want active", status)
	}
	if state := w.review(t); state.Status != "active" || state.Candidate.CandidateCommit != candidate.CandidateCommit {
		t.Fatalf("ferry review after approval %+v", state)
	}
	ferryCandidate := candidate

	// Switch to PM-JAY: its SYN-001 verdicts are unchanged/ineligible,
	// the opposite of the ferry meaning of the same ID.
	w.switchTo(t, scheme.PMJAY)
	pmjayView := w.view(t)
	if pmjayView.Scheme != scheme.PMJAY || pmjayView.Jurisdiction != "IN" || pmjayView.EvaluationDate != "2024-10-29" {
		t.Fatalf("pmjay workspace %+v", pmjayView)
	}
	pmjayRun := w.preview(t, "pmjay-preview")
	pmjayDetail := w.caseDetail(t, pmjayRun.RunID, "SYN-001")
	if pmjayDetail.Old.Verdict != policy.Ineligible || pmjayDetail.New.Verdict != policy.Ineligible || pmjayDetail.Group != policy.Unchanged {
		t.Fatalf("pmjay SYN-001 got %s/%s %s, want ineligible/ineligible unchanged", pmjayDetail.Old.Verdict, pmjayDetail.New.Verdict, pmjayDetail.Group)
	}
	pmjayCandidate := w.review(t).Candidate
	if pmjayCandidate.Scheme != scheme.PMJAY {
		t.Fatalf("pmjay candidate %+v", pmjayCandidate)
	}

	// Switch back: the ferry approval and candidate are intact.
	w.switchTo(t, "ferry")
	back := w.review(t)
	if back.Status != "active" || back.Candidate.CandidateCommit != ferryCandidate.CandidateCommit || back.Candidate.Branch != ferryCandidate.Branch {
		t.Fatalf("ferry state after switch round trip %+v", back)
	}
	if detail := w.caseDetail(t, run.RunID, "SYN-001"); detail.New.Verdict != policy.Eligible {
		t.Fatalf("ferry SYN-001 after switch back %+v", detail)
	}

	// Restart over the same stores: the active ferry candidate and its
	// approval survive, a monitor refresh drafts nothing new, and the
	// same preview key returns the same run.
	w.close()
	w = openExt(t, dir, registry, ferryScheme)
	defer w.close()
	if view := w.view(t); view.Scheme != "ferry" || !view.Approved {
		t.Fatalf("restarted workspace %+v", view)
	}
	w.do(t, "POST", "/api/monitor", "refresh", "", 200)
	restarted := w.review(t)
	if restarted.Candidate.CandidateCommit != ferryCandidate.CandidateCommit || restarted.Candidate.Branch != ferryCandidate.Branch || restarted.Status != "active" {
		t.Fatalf("restarted ferry review %+v", restarted)
	}
	if again := w.preview(t, "ferry-preview"); again.RunID != run.RunID {
		t.Fatalf("restart preview got run %s, want %s (duplicate candidate or run)", again.RunID, run.RunID)
	}
	if after := w.review(t); after.Candidate.CandidateCommit != ferryCandidate.CandidateCommit {
		t.Fatalf("candidate changed after restart preview %+v", after)
	}
}

// The loader refuses a bundle whose manifest layout, suite or approval
// does not belong to the scheme it claims to be.
func TestExtensibilityRefusals(t *testing.T) {
	t.Run("unknown schema version", func(t *testing.T) {
		files := fictionalFiles(t)
		path := fictionalManifest
		files[path] = &fstest.MapFile{Data: bytes.Replace(files[path].Data, []byte(`"schema": 1`), []byte(`"schema": 2`), 1)}
		if _, err := scheme.Load(files, path, fictionalAdapter{}); err == nil {
			t.Fatal("loader accepted schema version 2")
		} else if !strings.Contains(err.Error(), "schema must be 1") {
			t.Fatalf("schema 2 refusal %q does not name the supported schema", err)
		}
	})

	t.Run("mutated ferry suite digest", func(t *testing.T) {
		// One check DOB moved by a day: every field stays valid for the
		// ferry scheme, so only the pinned suite digest can refuse it.
		files := fictionalFiles(t)
		suitePath := fictionalDir + "/tests.json"
		mutated := bytes.Replace(files[suitePath].Data, []byte(`"date_of_birth": "2010-05-01"`), []byte(`"date_of_birth": "2010-05-02"`), 1)
		if bytes.Equal(mutated, files[suitePath].Data) {
			t.Fatal("suite mutation did not change the ferry suite")
		}
		files[suitePath] = &fstest.MapFile{Data: mutated}
		if _, err := scheme.Load(files, fictionalManifest, fictionalAdapter{}); err == nil {
			t.Fatal("loader accepted a ferry suite that is not the reviewed suite")
		} else if !strings.Contains(err.Error(), "not the reviewed suite") {
			t.Fatalf("mutated ferry suite refusal %q is not the digest check", err)
		}
	})

	t.Run("swapped suite", func(t *testing.T) {
		pmjaySuite, err := os.ReadFile(filepath.Join("..", "..", "internal", "evalrun", "testdata", "tests.json"))
		check(t, err)
		files := fictionalFiles(t)
		files[fictionalDir+"/tests.json"] = &fstest.MapFile{Data: pmjaySuite}
		if _, err := scheme.Load(files, fictionalManifest, fictionalAdapter{}); err == nil {
			t.Fatal("loader accepted PM-JAY's suite for the ferry scheme")
		}
	})

	t.Run("mismatched approval", func(t *testing.T) {
		registry, _, ferryScheme := ferryRegistry(t)
		w := openExt(t, t.TempDir(), registry, ferryScheme)
		defer w.close()

		ferryRun := w.preview(t, "ferry-preview")
		ferryCandidate := w.review(t).Candidate
		if state := w.review(t); state.Status != "pending" {
			t.Fatalf("ferry candidate status %q, want pending", state.Status)
		}

		w.switchTo(t, scheme.PMJAY)
		pmjayRun := w.preview(t, "pmjay-preview")
		pmjayCandidate := w.review(t).Candidate

		w.switchTo(t, "ferry")
		pmjayBody := func(runID string) string {
			body, err := json.Marshal(history.ApprovalRequest{
				RunID: runID, Branch: pmjayCandidate.Branch,
				BaseCommit: pmjayCandidate.BaseCommit, CandidateCommit: pmjayCandidate.CandidateCommit,
			})
			check(t, err)
			return string(body)
		}
		// Pending state: an approval carrying PM-JAY's commits is refused
		// before any correct ferry approval exists, so the 409 cannot be
		// the stale gate for an already-active candidate. The ferry run ID
		// is the latest owned run, so that attempt isolates the
		// candidate/commit mismatch; PM-JAY's own run ID is refused alike.
		for _, runID := range []string{ferryRun.RunID, pmjayRun.RunID} {
			w.do(t, "POST", "/api/approve", "pending-mismatch-"+runID, pmjayBody(runID), 409)
		}
		if state := w.review(t); state.Status != "pending" || state.Candidate.CandidateCommit != ferryCandidate.CandidateCommit {
			t.Fatalf("ferry pending state changed by mismatched approval %+v", state)
		}
		var approvals int
		check(t, w.db.Reader().QueryRowContext(t.Context(), `SELECT count(*) FROM approvals WHERE id=?`, ferryCandidate.CandidateCommit).Scan(&approvals))
		if approvals != 0 {
			t.Fatalf("mismatched approval wrote %d approval rows for the ferry candidate", approvals)
		}

		if status := approveFerry(t, w, ferryRun.RunID, ferryCandidate); status != "active" {
			t.Fatalf("ferry approval status %q", status)
		}

		// Active state: PM-JAY's commits are still refused under either
		// run ID, and the active ferry candidate is unchanged.
		for _, runID := range []string{ferryRun.RunID, pmjayRun.RunID} {
			w.do(t, "POST", "/api/approve", "accept-"+runID, pmjayBody(runID), 409)
		}
		state := w.review(t)
		if state.Status != "active" || state.Candidate.CandidateCommit != ferryCandidate.CandidateCommit {
			t.Fatalf("ferry active state changed by mismatched approval %+v", state)
		}
	})
}

// TestExtensibilityFictionalTransportGate exercises the ferry transport's
// pre-publication gate directly. It mirrors monitor.PMJAYReplay
// (internal/monitor/pib.go): before the published instant the replay
// answers the listing with 204 NoContent, which monitor's fetch treats as
// an empty Historical listing (internal/monitor/monitor.go,
// StatusNoContent for the listing URL in Historical mode). At or after
// the instant the recorded listing is served; the release URL always
// serves its bytes.
func TestExtensibilityFictionalTransportGate(t *testing.T) {
	files := fictionalFiles(t)
	listing, err := fs.ReadFile(files, fictionalDir+"/listing.html")
	check(t, err)
	release, err := fs.ReadFile(files, fictionalDir+"/release.html")
	check(t, err)
	documentURL, err := monitor.PIB.DocumentURL(fictionalReleaseID)
	check(t, err)

	roundTrip := func(url string, at time.Time) (*http.Response, error) {
		recording, err := (fictionalAdapter{clock: func() time.Time { return at }}).Recording(files)
		check(t, err)
		if recording.Transport == nil {
			t.Fatal("ferry recording has no transport")
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		check(t, err)
		return recording.Transport.RoundTrip(req)
	}
	readBody := func(res *http.Response) []byte {
		t.Helper()
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		check(t, err)
		return data
	}

	before := fictionalPublished.Add(-time.Second)
	res, err := roundTrip(monitor.PIB.Listing(), before)
	check(t, err)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("listing before publication got %d, want 204 NoContent", res.StatusCode)
	}
	if data := readBody(res); len(data) != 0 {
		t.Fatalf("listing before publication body %q, want empty", data)
	}

	for _, at := range []time.Time{fictionalPublished, fictionalPublished.Add(time.Hour)} {
		res, err := roundTrip(monitor.PIB.Listing(), at)
		check(t, err)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("listing at %s got %d, want 200", at, res.StatusCode)
		}
		if data := readBody(res); !bytes.Equal(data, listing) {
			t.Fatalf("listing at %s body is not the recorded listing", at)
		}
	}

	for _, at := range []time.Time{before, fictionalPublished} {
		res, err := roundTrip(documentURL, at)
		check(t, err)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("release at %s got %d, want 200", at, res.StatusCode)
		}
		if data := readBody(res); !bytes.Equal(data, release) {
			t.Fatalf("release at %s body is not the recorded release", at)
		}
	}

	if _, err := roundTrip("https://example.invalid/unknown", fictionalPublished); err == nil {
		t.Fatal("transport served an unknown URL")
	}
}

func buildEvaluator(t *testing.T, dir string) string {
	t.Helper()
	binary := filepath.Join(dir, "ripple-eval")
	cmd := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-buildvcs=false", "-o", binary, "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("evaluator build: %v %s", err, b)
	}
	return binary
}

// The same standalone evaluator binary that runs PM-JAY and Ireland in
// TestBothCountriesSameEvaluatorBinary runs the fictional bundle staged
// from its loaded data files, with no scheme-specific code. Unlike the
// replay test's group-only CaseRow join, the loop below pins old verdict,
// new verdict and group for every ferry case.
func TestExtensibilityStagedBinary(t *testing.T) {
	root := t.TempDir()
	binary := buildEvaluator(t, root)
	files := fictionalFiles(t)
	loaded := loadFictional(t, files)
	recording, err := loaded.Recording()
	check(t, err)
	baseline, err := fs.ReadFile(files, loaded.Files.Baseline)
	check(t, err)

	stage := filepath.Join(root, "ferry")
	check(t, os.MkdirAll(stage, 0o700))
	inputs := evalrun.Inputs{
		evalrun.SchemeFile:    loaded.Manifest,
		evalrun.OldPolicyFile: baseline,
		evalrun.NewPolicyFile: recording.Rule,
		evalrun.TestsFile:     loaded.Tests,
		evalrun.CasesFile:     loaded.Cases,
	}
	for name, data := range inputs {
		check(t, os.WriteFile(filepath.Join(stage, name), data, 0o600))
	}
	run := exec.CommandContext(t.Context(), binary, "run")
	run.Dir = stage
	if b, err := run.CombinedOutput(); err != nil {
		t.Fatalf("evaluator rejected the ferry bundle: %v %s", err, b)
	}
	raw, err := os.ReadFile(filepath.Join(stage, evalrun.ResultsFile))
	check(t, err)
	t.Logf("ferry results.json sha256 %s", digest(raw))
	var report evalrun.Report
	check(t, json.Unmarshal(raw, &report))
	if report.Status != evalrun.Pass || report.Scheme != "ferry" || report.EvaluationDate != "2026-01-01" {
		t.Fatalf("report %+v", report)
	}
	if report.Comparison == nil {
		t.Fatal("report has no comparison")
	}
	answers, wantCounts := ferryAnswers(t)
	for group, want := range wantCounts {
		if report.Comparison.Counts[group] != want {
			t.Fatalf("counts %v, want %v from answers", report.Comparison.Counts, wantCounts)
		}
	}
	if len(report.Comparison.Changes) != len(answers) {
		t.Fatalf("got %d changes, want %d", len(report.Comparison.Changes), len(answers))
	}
	for _, change := range report.Comparison.Changes {
		want, ok := answers[change.ID]
		if !ok || change.Old.Verdict != want.Old || change.New.Verdict != want.New || change.Group != want.Group {
			t.Fatalf("change %s got %s/%s %s, want %+v", change.ID, change.Old.Verdict, change.New.Verdict, change.Group, want)
		}
	}
}
