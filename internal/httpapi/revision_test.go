package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/history"
)

// revisable stands in for PIB and the model, like official, but serves a real
// listing and mutex-guarded page texts so a test can revise one release (or
// only its page furniture) between source checks. The model quotes whatever
// public text it was given, so a redraft after a revision cites the new text.
type revisable struct {
	mu     sync.Mutex
	text   string
	other  string
	footer string
	script int
	models atomic.Int32
}

func (o *revisable) setText(s string)  { o.mu.Lock(); defer o.mu.Unlock(); o.text = s }
func (o *revisable) setOther(s string) { o.mu.Lock(); defer o.mu.Unlock(); o.other = s }
func (o *revisable) setFooter(s string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.footer = s
}

func (o *revisable) RoundTrip(r *http.Request) (*http.Response, error) {
	reply := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if r.URL.Host == "www.pib.gov.in" {
		o.mu.Lock()
		text, other, footer := o.text, o.other, o.footer
		o.script++
		n := o.script
		o.mu.Unlock()
		if r.URL.Path == "/allRel.aspx" {
			return reply(`<a href="/PressReleasePage.aspx?PRID=2069177">drafted</a><a href="/PressReleasePage.aspx?PRID=9999999">unrelated</a>`)
		}
		if r.URL.Query().Get("PRID") == "9999999" {
			text = other
		}
		return reply(`<div id="PrDateTime">Posted On: 29 OCT 2024 3:09PM by PIB Delhi</div><div id="pibReleaseBody"><p>` + text + `</p><script>` + string(rune('a'+n%26)) + `</script></div>` + footer)
	}
	o.models.Add(1)
	raw, _ := io.ReadAll(r.Body)
	var q struct{ Instructions, Input string }
	var in map[string]any
	if json.Unmarshal(raw, &q) != nil || json.Unmarshal([]byte(q.Input), &in) != nil {
		return nil, errors.New("bad request")
	}
	text := "VERIFIED"
	if strings.Contains(q.Instructions, "Answer only RELEVANT") {
		text = "RELEVANT"
	} else if strings.Contains(q.Instructions, "Produce only") {
		text = faithfulText(in)
	}
	body, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}})
	return reply(string(body))
}

func faithfulText(in map[string]any) string {
	date, _ := in["confirmed_date"].(string)
	if date == "" {
		date = "2024-10-29"
	}
	passage, _ := in["text"].(string)
	b, _ := json.Marshal(map[string]any{
		"version": "senior", "effective_from": date, "fields": in["fields"],
		"evidence": map[string]any{"baseline": in["baseline"], "expansion": map[string]any{"passage": passage, "source_sha256": in["source_sha256"], "location": in["location"]}},
		"expression": map[string]any{"op": "any", "children": []any{
			map[string]any{"op": "eq", "field": "previously_eligible", "value": true, "clause_id": "baseline"},
			map[string]any{"op": "gte", "field": "age_on_date", "value": 70, "clause_id": "expansion"}}},
	})
	return string(b)
}

// Live limits are copied into each monitor at open, so relaxing the package
// values for one test (and restoring them in cleanup) only affects monitors
// that test opens: a source check must re-read immediately instead of
// honouring the production recheck interval.
func relaxLiveLimits(t *testing.T) {
	t.Helper()
	old := liveLimits
	liveLimits.Interval, liveLimits.Recheck, liveLimits.Pause, liveLimits.Single = 0, 0, 0, 0
	t.Cleanup(func() { liveLimits = old })
}

func openRevising(t *testing.T, dir string, o *revisable) (*API, *httptest.Server) {
	t.Helper()
	a, err := openMode(t, dir, ModeLive, Live{OpenCodeAPIKey: providerCanary, Transport: o,
		Sandcovery: sandcovery.Config{APIKey: providerCanary, HTTPClient: &http.Client{Transport: &cloud{}}}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	t.Cleanup(s.Close)
	return a, s
}

const revisedQuote = "the Prime Minister launched expansion of health coverage to all senior citizens aged 70 years and above, including people in remote districts."

func draftRevisable(t *testing.T, s *httptest.Server, key string) Extraction {
	t.Helper()
	request(t, s, "alice", "POST", "/api/amendments", key, ask, 202)
	e := settled(t, s)
	if e.Status != agent.Reviewed {
		t.Fatalf("extraction: %+v", e)
	}
	return e
}

func approveBody(t *testing.T, state reviewState, runID string) string {
	t.Helper()
	body, _ := json.Marshal(history.ApprovalRequest{RunID: runID, Branch: state.Candidate.Branch, BaseCommit: state.Candidate.BaseCommit, CandidateCommit: state.Candidate.CandidateCommit})
	return string(body)
}

func TestRevisionBlocksStaleApprovalAndRedraft(t *testing.T) {
	relaxLiveLimits(t)
	dir := t.TempDir()
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	a, s := openRevising(t, dir, o)
	e := draftRevisable(t, s, "one")

	before := reviewOf(t, s, "/api/review")
	if before.Revision == nil || before.Revision.Revised || before.Revision.ReleaseID != "2069177" ||
		before.Revision.CitedSHA256 != e.Source || before.Revision.LatestSHA256 != e.Source ||
		before.Revision.CitedTextSHA256 != before.Revision.LatestTextSHA256 ||
		before.Revision.URL != "https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3" ||
		before.Revision.CitedPublishedAt.IsZero() || before.Revision.CitedDiscoveredAt.IsZero() {
		t.Fatalf("clean review revision: %+v", before.Revision)
	}

	// The stale tab: review and preview captured now, approval sent later.
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	staleApproval := approveBody(t, before, run.RunID)

	o.setText(revisedQuote)
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)

	revised := reviewOf(t, s, "/api/review")
	rev := revised.Revision
	if rev == nil || !rev.Revised || revised.Status != "pending" ||
		rev.CitedSHA256 != e.Source || rev.LatestSHA256 == e.Source ||
		rev.CitedTextSHA256 == rev.LatestTextSHA256 ||
		rev.CitedPublishedAt.IsZero() || !rev.CitedPublishedAt.Equal(rev.LatestPublishedAt) ||
		rev.LatestDiscoveredAt.Before(rev.CitedDiscoveredAt) ||
		revised.Candidate.CandidateCommit != before.Candidate.CandidateCommit {
		t.Fatalf("revised review: %+v status %q", rev, revised.Status)
	}
	src, err := a.active().monitor.Find(t.Context(), e.Source)
	if err != nil || src.Text != quote {
		t.Fatalf("cited evidence changed: %v %q", err, src.Text)
	}

	if got := request(t, s, "alice", "POST", "/api/approve", "approve", staleApproval, 409); !strings.Contains(got, "revised") {
		t.Fatalf("stale approval: %q", got)
	}
	var approvals int
	if err := a.db.Reader().QueryRowContext(t.Context(), `SELECT count(*) FROM approvals WHERE id=?`, before.Candidate.CandidateCommit).Scan(&approvals); err != nil || approvals != 0 {
		t.Fatalf("approval recorded despite revision: %d %v", approvals, err)
	}
	if state := reviewOf(t, s, "/api/review"); state.Status != "pending" || state.Candidate.CandidateCommit != before.Candidate.CandidateCommit {
		t.Fatalf("draft moved after refused approval: %q", state.Status)
	}

	// The revision is derived from the monitor database, so a restart (the
	// draft restored without another model call) still shows and gates it.
	models := o.models.Load()
	s.Close()
	a.Close()
	a.db.Close()
	a.history.Close()
	a, s = openRevising(t, dir, o)
	if state := reviewOf(t, s, "/api/review"); state.Revision == nil || !state.Revision.Revised ||
		state.Revision.CitedSHA256 != rev.CitedSHA256 || state.Revision.LatestSHA256 != rev.LatestSHA256 {
		t.Fatalf("revision lost on restart: %+v", state.Revision)
	}
	if got := o.models.Load(); got != models {
		t.Fatalf("model calls across restart: %d, want %d", got, models)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve-restart", staleApproval, 409)

	// Redrafting from the same release cites the revised text and replaces
	// the stale draft; the new draft approves normally.
	e2 := draftRevisable(t, s, "redraft")
	redrafted := reviewOf(t, s, "/api/review")
	if e2.Source == e.Source || redrafted.Revision == nil || redrafted.Revision.Revised ||
		redrafted.Revision.CitedSHA256 != e2.Source || redrafted.Revision.LatestSHA256 != e2.Source ||
		redrafted.Candidate.CandidateCommit == before.Candidate.CandidateCommit {
		t.Fatalf("redrafted review: %+v", redrafted.Revision)
	}
	run2 := startRun(t, s, "run2")
	awaitRun(t, s, run2.RunID)
	request(t, s, "alice", "POST", "/api/approve", "approve-redraft", approveBody(t, redrafted, run2.RunID), 200)
	if state := reviewOf(t, s, "/api/review"); state.Status != "active" {
		t.Fatalf("redrafted approval: %q", state.Status)
	}
}

func TestRevisionIgnoresDecorationOnlyChange(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	a, s := openRevising(t, t.TempDir(), o)
	draftRevisable(t, s, "one")
	state := reviewOf(t, s, "/api/review")
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)

	// Only page furniture outside the release body changes.
	o.setFooter(`<footer>PIB page furniture refreshed</footer>`)
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)

	docs, err := a.active().monitor.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	duplicates := 0
	for _, d := range docs {
		if d.ID == "2069177" && d.Status == "duplicate" {
			duplicates++
		}
	}
	after := reviewOf(t, s, "/api/review")
	if after.Revision == nil || after.Revision.Revised || duplicates == 0 ||
		after.Revision.LatestSHA256 != after.Revision.CitedSHA256 {
		t.Fatalf("decoration read as revision: %+v duplicates %d", after.Revision, duplicates)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, state, run.RunID), 200)
	if state := reviewOf(t, s, "/api/review"); state.Status != "active" {
		t.Fatalf("approval after decoration: %q", state.Status)
	}
}

func TestRevisionIgnoresUnrelatedRelease(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	a, s := openRevising(t, t.TempDir(), o)
	draftRevisable(t, s, "one")
	request(t, s, "alice", "POST", "/api/monitor", "check", "", 200)

	o.setOther("An unrelated release about trade, ports and shipping lanes.")
	request(t, s, "alice", "POST", "/api/monitor", "check2", "", 200)

	// Positive control: the unrelated release's revision really was
	// recorded, so its absence from the drafted release's warning is a
	// real miss-avoidance, not a failed check.
	docs, err := a.active().monitor.History(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var unrelated []struct{ textSHA, text string }
	for _, d := range docs {
		if d.ID == "9999999" && d.Status == "pending" {
			unrelated = append(unrelated, struct{ textSHA, text string }{d.TextSHA256, d.Text})
		}
	}
	if len(unrelated) != 2 || unrelated[0].textSHA == unrelated[1].textSHA ||
		unrelated[1].text != "An unrelated release about trade, ports and shipping lanes." {
		t.Fatalf("unrelated revision not recorded: %+v", unrelated)
	}

	state := reviewOf(t, s, "/api/review")
	if state.Revision == nil || state.Revision.Revised || state.Revision.ReleaseID != "2069177" {
		t.Fatalf("unrelated revision attributed to draft: %+v", state.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, state, run.RunID), 200)
}

// Restoring the originally cited text (as new page bytes with the same
// extracted text) is the latest readable text again, so the warning clears
// even though the latest byte digest differs from the cited one.
func TestRevisionRestoredTextClearsWarning(t *testing.T) {
	relaxLiveLimits(t)
	o := &revisable{text: quote, other: "An unrelated release about trade and ports."}
	_, s := openRevising(t, t.TempDir(), o)
	draftRevisable(t, s, "one")
	before := reviewOf(t, s, "/api/review")
	if before.Revision == nil || before.Revision.Revised {
		t.Fatalf("clean review revision: %+v", before.Revision)
	}

	o.setText(revisedQuote)
	request(t, s, "alice", "POST", "/api/monitor", "check-revised", "", 200)
	if state := reviewOf(t, s, "/api/review"); state.Revision == nil || !state.Revision.Revised {
		t.Fatalf("revised review: %+v", state.Revision)
	}

	o.setText(quote)
	request(t, s, "alice", "POST", "/api/monitor", "check-restored", "", 200)
	restored := reviewOf(t, s, "/api/review")
	if restored.Revision == nil || restored.Revision.Revised ||
		restored.Revision.CitedTextSHA256 != restored.Revision.LatestTextSHA256 ||
		restored.Revision.LatestSHA256 == restored.Revision.CitedSHA256 {
		t.Fatalf("restored text still reads as revision: %+v", restored.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, restored, run.RunID), 200)
}

// A monitor storage failure must not fail review reads: the revision
// warning is advisory, so /api/review still answers (with no revision info)
// while approval, which recomputes the check directly, fails closed. The
// replay workspace is used because its evidence verification reads the
// archive, isolating the revision storage failure at the approval gate; in
// live mode the same dropped table also (correctly) blocks evidence
// verification, so approval would stop earlier with 409.
func TestRevisionStorageErrorFailsClosedOnlyAtApproval(t *testing.T) {
	a, s, stop := workspace(t, t.TempDir())
	defer stop()
	state := reviewOf(t, s, "/api/review")
	if state.Revision == nil || state.Revision.Revised {
		t.Fatalf("replay review revision: %+v", state.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	body := approveBody(t, state, run.RunID)

	if _, err := a.db.Writer().ExecContext(t.Context(), `DROP TABLE monitored_documents`); err != nil {
		t.Fatal(err)
	}
	raw := request(t, s, "alice", "GET", "/api/review", "", "", 200)
	if strings.Contains(raw, `"revision"`) {
		t.Fatalf("review reported a revision with monitor storage gone: %s", raw)
	}
	var afterState reviewState
	if err := json.Unmarshal([]byte(raw), &afterState); err != nil || afterState.Revision != nil || afterState.Status != "pending" {
		t.Fatalf("review after storage loss: %s %v", raw, err)
	}
	request(t, s, "alice", "POST", "/api/approve", "approve-storage", body, 503)
}

func TestReplayReviewReportsNoRevision(t *testing.T) {
	_, s, stop := workspace(t, t.TempDir())
	defer stop()
	state := reviewOf(t, s, "/api/review")
	if state.Revision == nil || state.Revision.Revised || state.Revision.ReleaseID != "2069177" {
		t.Fatalf("replay revision: %+v", state.Revision)
	}
	run := startRun(t, s, "run")
	awaitRun(t, s, run.RunID)
	request(t, s, "alice", "POST", "/api/approve", "approve", approveBody(t, state, run.RunID), 200)
	if state := reviewOf(t, s, "/api/review"); state.Status != "active" || state.Revision == nil || state.Revision.Revised {
		t.Fatalf("replay approval: %q %+v", state.Status, state.Revision)
	}
}

// A cited digest that is not a pending monitored document (legacy, synthetic
// or sandbox-stored policies) yields no revision information; approval's
// evidence verification remains the gate for those candidates.
func TestRevisionUnknownCitedDigestIsNotRevised(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &offline{}})
	if err != nil {
		t.Fatal(err)
	}
	st := a.active()
	for name, file := range map[string]string{"recorded": "../../testdata/rules/new-policy.json", "no expansion": "../../testdata/rules/old-policy.json"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		info, err := revisionOf(t.Context(), st, history.Candidate{NewPolicy: raw})
		if err != nil || info != nil {
			t.Fatalf("%s: %+v %v", name, info, err)
		}
	}
	if info, err := revisionOf(t.Context(), st, history.Candidate{NewPolicy: []byte(`{`)}); err != nil || info != nil {
		t.Fatalf("unparseable: %+v %v", info, err)
	}
	if info, err := revisionOf(t.Context(), &schemeState{}, history.Candidate{}); err != nil || info != nil {
		t.Fatalf("no monitor: %+v %v", info, err)
	}
}

// Both schemes share the live monitor tables, so a same-ID row whose URL the
// scheme's source does not call canonical must never read as a revision.
func TestRevisionIgnoresNonCanonicalSameID(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &offline{}})
	if err != nil {
		t.Fatal(err)
	}
	const citedSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	insert := func(sha, textSHA, url, discovered string) {
		t.Helper()
		if _, err := a.db.Writer().ExecContext(t.Context(), `INSERT INTO monitored_documents(mode,document_id,canonical_url,sha256,text_sha256,passage,published_at,discovered_at,status) VALUES('Live','2069177',?,?,?,?,?,?,'pending')`,
			url, sha, textSHA, "text", "2024-10-29T09:39:00Z", discovered); err != nil {
			t.Fatal(err)
		}
	}
	insert(citedSHA, strings.Repeat("1", 64), "https://www.pib.gov.in/PressReleasePage.aspx?PRID=2069177&lang=1&reg=3", "2026-12-13T01:00:00Z")
	insert(strings.Repeat("b", 64), strings.Repeat("2", 64), "https://www.gov.ie/en/department-of-health/press-releases/revised/", "2026-12-13T02:00:00Z")

	raw, err := os.ReadFile("../../testdata/rules/new-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), "c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826", citedSHA, 1))
	info, err := revisionOf(t.Context(), a.active(), history.Candidate{NewPolicy: raw})
	if err != nil || info == nil || info.Revised || info.LatestSHA256 != citedSHA {
		t.Fatalf("non-canonical row read as revision: %+v %v", info, err)
	}
}
