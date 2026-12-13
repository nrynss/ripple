package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
)

const quote = "the Prime Minister launched expansion of health coverage to all senior citizens aged 70 years and above."

// official stands in for PIB and the model. Each page read varies, as on the
// real site. model answers the draft; nil uses a faithful one.
type official struct {
	pages, models atomic.Int32
	text          string
	model         func(in map[string]any) string
	fail          atomic.Bool
	hold          chan struct{}
	prompts       sync.Map
}

func (o *official) RoundTrip(r *http.Request) (*http.Response, error) {
	reply := func(body string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	if r.URL.Host == "www.pib.gov.in" {
		n := o.pages.Add(1)
		if o.fail.Load() {
			return nil, errors.New("down " + providerCanary)
		}
		return reply(`<div id="PrDateTime">Posted On: 29 OCT 2024 3:09PM by PIB Delhi</div><div id="pibReleaseBody"><p>` + o.text + `</p><script>` + string('a'+rune(n)) + `</script></div>`)
	}
	o.models.Add(1)
	raw, _ := io.ReadAll(r.Body)
	o.prompts.Store(string(raw), true)
	var q struct{ Instructions, Input string }
	var in map[string]any
	if json.Unmarshal(raw, &q) != nil || json.Unmarshal([]byte(q.Input), &in) != nil {
		return nil, errors.New("bad request")
	}
	if o.hold != nil {
		select {
		case <-o.hold:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	text := "VERIFIED"
	if strings.Contains(q.Instructions, "Answer only RELEVANT") {
		text = "RELEVANT"
	} else if strings.Contains(q.Instructions, "Produce only") {
		if o.model != nil {
			text = o.model(in)
		} else {
			text = faithful(in)
		}
	}
	body, _ := json.Marshal(map[string]any{"status": "completed", "output": []any{map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}}})
	return reply(string(body))
}

func faithful(in map[string]any) string {
	date, _ := in["confirmed_date"].(string)
	if date == "" {
		date = "2024-10-29"
	}
	b, _ := json.Marshal(map[string]any{
		"version": "senior", "effective_from": date, "fields": in["fields"],
		"evidence": map[string]any{"baseline": in["baseline"], "expansion": map[string]any{"passage": quote, "source_sha256": in["source_sha256"], "location": in["location"]}},
		"expression": map[string]any{"op": "any", "children": []any{
			map[string]any{"op": "eq", "field": "previously_eligible", "value": true, "clause_id": "baseline"},
			map[string]any{"op": "gte", "field": "age_on_date", "value": 70, "clause_id": "expansion"}}},
	})
	return string(b)
}

// cloud answers Sandcovery's API with the offline evaluator, so the real
// client labels the run live. Nothing is uploaded or executed.
type cloud struct{ impact.ReplayProvider }

func (c *cloud) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if r.Body != nil {
		body, _ = io.ReadAll(r.Body)
	}
	reply := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	fail := func(error) (*http.Response, error) { return reply(404, `{}`) }
	_, rest, _ := strings.Cut(r.URL.Path, "/sandboxes")
	id, action, _ := strings.Cut(strings.TrimPrefix(rest, "/"), "/")
	path := r.URL.Query().Get("path")
	switch {
	case rest == "" && r.Method == "POST":
		id, err := c.Create(r.Context(), sandbox.CreateSpec{TTL: time.Minute})
		if err != nil {
			return fail(err)
		}
		return reply(201, `{"id":"`+id+`","status":"running"}`)
	case r.Method == "PUT":
		if err := c.Put(r.Context(), id, path, bytes.NewReader(body), path == impact.EvaluatorFile); err != nil {
			return fail(err)
		}
		return reply(200, `{}`)
	case action == "exec/stream":
		code := 0
		if !bytes.Contains(body, []byte("chmod")) {
			var err error
			if code, err = c.Exec(r.Context(), id, sandbox.ExecRequest{Argv: []string{"./ripple-eval", "run"}}, io.Discard, io.Discard); err != nil {
				return fail(err)
			}
		}
		return reply(200, fmt.Sprintf("data: {\"type\":\"exit\",\"exit_code\":%d}\n\n", code))
	case action == "files/content":
		f, err := c.Get(r.Context(), id, path)
		if err != nil {
			return fail(err)
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: f}, nil
	case r.Method == "DELETE":
		if err := c.Destroy(r.Context(), id); err != nil {
			return fail(err)
		}
		return reply(200, `{}`)
	case r.Method == "GET" && id != "":
		if ok, err := c.Inspect(r.Context(), id); err != nil || !ok {
			return fail(err)
		}
		return reply(200, `{"id":"`+id+`","status":"running"}`)
	}
	return nil, errors.New("unexpected request")
}

func openExtracting(t *testing.T, dir string, o *official) (*API, *httptest.Server) {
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

func latest(t *testing.T, s *httptest.Server) Extraction {
	t.Helper()
	var list []Extraction
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/amendments", "", "", 200)), &list); err != nil || len(list) == 0 {
		t.Fatal("missing extraction", err)
	}
	return list[0]
}

func settled(t *testing.T, s *httptest.Server) Extraction {
	t.Helper()
	for range 500 {
		if e := latest(t, s); e.Status != running && e.Status != proposing {
			return e
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("extraction did not finish")
	return Extraction{}
}

const ask = `{"release_id":"2069177","effective_from":"2024-10-29"}`

func TestLiveAmendment(t *testing.T) {
	dir := t.TempDir()
	o := &official{text: quote}
	a, s := openExtracting(t, dir, o)
	for _, bad := range []string{`{}`, `{"release_id":"../x"}`, `{"release_id":"1","url":"http://x"}`, `{"release_id":"1","effective_from":"tomorrow"}`, `{"release_id":"1","effective_from":"2024-10-30"}`, `{"release_id":"1","effective_from":"1024-10-29"}`} {
		request(t, s, "alice", "POST", "/api/amendments", "bad", bad, 400)
	}
	first := request(t, s, "alice", "POST", "/api/amendments", "one", ask, 202)
	if e := settled(t, s); e.Status != agent.Reviewed || e.Reviewer != "alice" || e.EffectiveFrom != "2024-10-29" || e.Source == "" || e.FinishedAt == "" {
		t.Fatalf("%+v", e)
	}
	calls := o.models.Load()
	if calls != 3 {
		t.Fatal("model calls", calls)
	}
	// A repeated request reports the first one.
	if again := request(t, s, "alice", "POST", "/api/amendments", "one", ask, 202); again != first || o.models.Load() != calls {
		t.Fatal("repeated request called the model")
	}
	o.prompts.Range(func(k, _ any) bool {
		for _, private := range []string{providerCanary, "SYN-", "alice", "household", "reviewer"} {
			if strings.Contains(k.(string), private) {
				t.Fatal("prompt holds", private)
			}
		}
		return true
	})
	if v, _ := view(t, s); !v.Amendment {
		t.Fatal("amendment missing from the workspace")
	}
	c := a.current()
	var state reviewState
	review := func(s *httptest.Server) reviewState {
		var st reviewState
		if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/review", "", "", 200)), &st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	if state = review(s); state.Status != "pending" || state.DatedBy != "alice" || state.Candidate.CandidateCommit != c.CandidateCommit {
		t.Fatal(state.Status)
	}

	// A restart reopens the same draft without calling the model.
	s.Close()
	a.Close()
	a.db.Close()
	a.history.Close()
	a, s = openExtracting(t, dir, o)
	if review(s).Candidate.CandidateCommit != c.CandidateCommit || o.models.Load() != calls || o.pages.Load() != 1 {
		t.Fatal("restart changed or repeated the extraction")
	}
	var run Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "run", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	if events := request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/events", "", "", 200); !strings.Contains(events, "event: done") || !strings.Contains(events, `"mode":"live"`) {
		t.Fatal(events)
	}
	body, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(body), 200)
	if v, _ := view(t, s); review(s).Status != "active" || !v.Approved {
		t.Fatal("not active")
	}
	if got := request(t, s, "alice", "POST", "/api/amendments", "two", ask, 409); !strings.Contains(got, "approved") {
		t.Fatal(got)
	}
	s.Close()
	a.Close()
	a.db.Close()
	a.history.Close()
	_, s = openExtracting(t, dir, o)
	if review(s).Status != "active" || !strings.Contains(request(t, s, "alice", "GET", "/api/impact", "", "", 200), `"active":true`) {
		t.Fatal("approval lost on restart")
	}
}

func TestLiveExtractionFailures(t *testing.T) {
	conditional := strings.TrimSuffix(quote, ".") + ", except those who already receive other benefits."
	for name, c := range map[string]struct {
		text, body, reason string
		model              func(map[string]any) string
		down               bool
	}{
		"source down":       {quote, ask, "could not be read", nil, true},
		"missing date":      {quote, `{"release_id":"2069177"}`, "", nil, false},
		"exception":         {conditional, ask, "", func(in map[string]any) string { return strings.Replace(faithful(in), "above.", "above", 1) }, false},
		"distant exclusion": {quote + " It helps. Trains run. The scheme was not implemented in two states.", ask, "mentions an exclusion", nil, false},
		"unsupported":       {quote, ask, "", func(map[string]any) string { return "UNSUPPORTED" }, false},
		"altered quote":     {quote, ask, "", func(in map[string]any) string { return strings.ReplaceAll(faithful(in), "70", "60") }, false},
		"ignored date":      {quote, ask, "incorrect confirmed date", func(in map[string]any) string { return strings.Replace(faithful(in), "2024-10-29", "2024-10-28", 1) }, false},
		"other source":      {quote, ask, "", func(in map[string]any) string { in["source_sha256"] = strings.Repeat("0", 64); return faithful(in) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			o := &official{text: c.text, model: c.model}
			o.fail.Store(c.down)
			a, s := openExtracting(t, t.TempDir(), o)
			request(t, s, "alice", "POST", "/api/amendments", "one", c.body, 202)
			e := settled(t, s)
			if e.Status != agent.NeedsReview || e.Reason == "" || !strings.Contains(e.Reason, c.reason) || strings.Contains(e.Reason, providerCanary) {
				t.Fatalf("%+v", e)
			}
			if a.hasAmendment() {
				t.Fatal("fell back to another amendment")
			}
			request(t, s, "alice", "GET", "/api/diff", "", "", 404)
			// Nothing is stuck: the reviewer can try again.
			o.fail.Store(false)
			o.model, o.text = nil, quote
			request(t, s, "alice", "POST", "/api/amendments", "again", ask, 202)
			if e := settled(t, s); e.Status != agent.Reviewed {
				t.Fatalf("%+v", e)
			}
		})
	}
}

func TestExtractionStopsWithTheService(t *testing.T) {
	dir := t.TempDir()
	o := &official{text: quote, hold: make(chan struct{})}
	a, s := openExtracting(t, dir, o)
	request(t, s, "alice", "POST", "/api/amendments", "one", ask, 202)
	for o.models.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	if got := request(t, s, "bob2", "POST", "/api/amendments", "two", ask, 401); strings.Contains(got, "id") {
		t.Fatal(got)
	}
	request(t, s, "alice", "POST", "/api/amendments", "two", ask, 409)
	done := make(chan struct{})
	go func() { a.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("shutdown waited for the model")
	}
	if e := latest(t, s); e.Status != interrupted || a.hasAmendment() {
		t.Fatalf("%+v", e)
	}
	// A crash leaves the row running. The next start marks it and calls nobody.
	if _, err := a.db.Writer().Exec(`UPDATE extractions SET status='running'`); err != nil {
		t.Fatal(err)
	}
	calls := o.models.Load()
	_, s = openExtracting(t, dir, o)
	if e := latest(t, s); e.Status != interrupted || o.models.Load() != calls {
		t.Fatalf("%+v", e)
	}
}

// A crash between saving a reviewed draft and proposing it resumes locally.
func TestProposalResumes(t *testing.T) {
	dir := t.TempDir()
	o := &official{text: quote}
	a, s := openExtracting(t, dir, o)
	request(t, s, "alice", "POST", "/api/amendments", "one", ask, 202)
	settled(t, s)
	c := a.current()
	if _, err := a.db.Writer().Exec(`UPDATE extractions SET status='proposing',finished_at=''`); err != nil {
		t.Fatal(err)
	}
	a.Close()
	calls := o.models.Load()
	a, s = openExtracting(t, dir, o)
	if e := latest(t, s); e.Status != agent.Reviewed || a.current().CandidateCommit != c.CandidateCommit || o.models.Load() != calls {
		t.Fatalf("%+v", e)
	}
}

func TestDraftReplacementRollback(t *testing.T) {
	a, s := openExtracting(t, t.TempDir(), &official{text: quote})
	request(t, s, "alice", "POST", "/api/amendments", "first", ask, 202)
	first := settled(t, s)
	if first.Status != agent.Reviewed {
		t.Fatalf("first draft: %+v", first)
	}
	st := a.active()
	previous := st.amendment.Load()
	db := a.db.Writer()
	// Stage a different reading and an unrelated scheme's reviewed row.
	if _, err := db.Exec(`INSERT INTO extractions(id,reviewer,scheme,request_key,release_id,effective_from,status,stage,source_sha256,candidate_json,started_at)
 SELECT 'next',reviewer,scheme,'second',release_id,effective_from,?,'proposal',source_sha256,replace(candidate_json,'"gte"','"gt"'),started_at
 FROM extractions WHERE id=?`, proposing, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO extractions(id,reviewer,scheme,request_key,release_id,effective_from,status,stage,started_at)
 SELECT 'other',reviewer,'ireland',request_key,release_id,effective_from,status,stage,started_at FROM extractions WHERE id=?`, first.ID); err != nil {
		t.Fatal(err)
	}
	// Abort the second UPDATE, after the new draft has been marked reviewed.
	if _, err := db.Exec(`CREATE TRIGGER reject_replacement BEFORE UPDATE OF status ON extractions
 WHEN NEW.status='replaced' BEGIN SELECT RAISE(ABORT,'replacement blocked'); END`); err != nil {
		t.Fatal(err)
	}
	if err := a.adopt(t.Context(), st, "next"); err == nil || !strings.Contains(err.Error(), "replacement blocked") {
		t.Fatalf("replacement failure: %v", err)
	}
	check := func(id, want string) {
		t.Helper()
		var status string
		if err := a.db.Reader().QueryRow("SELECT status FROM extractions WHERE id=?", id).Scan(&status); err != nil || status != want {
			t.Fatalf("%s: got %q, want %q (%v)", id, status, want, err)
		}
	}
	check("next", proposing)
	check(first.ID, agent.Reviewed)
	if st.amendment.Load() != previous {
		t.Fatal("failed adoption published the replacement")
	}
	if _, err := db.Exec("DROP TRIGGER reject_replacement"); err != nil {
		t.Fatal(err)
	}
	if err := a.adopt(t.Context(), st, "next"); err != nil {
		t.Fatal(err)
	}
	check("next", agent.Reviewed)
	check(first.ID, replaced)
	check("other", agent.Reviewed)
	if st.current().CandidateCommit == previous.candidate.CandidateCommit {
		t.Fatal("successful adoption kept the previous amendment")
	}
}

// A wrong first reading must not stop a later one of the same release and date.
func TestReplaceUnapprovedDraft(t *testing.T) {
	dir := t.TempDir()
	o := &official{text: quote}
	o.model = func(in map[string]any) string { return strings.Replace(faithful(in), `"gte"`, `"gt"`, 1) }
	a, s := openExtracting(t, dir, o)
	read := func(key string) string {
		request(t, s, "alice", "POST", "/api/amendments", key, ask, 202)
		if e := settled(t, s); e.Status != agent.Reviewed {
			t.Fatalf("%+v", e)
		}
		return a.current().CandidateCommit
	}
	wrong := read("one")
	var run Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "run", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/events", "", "", 200)
	o.model = nil
	right := read("two")
	c := a.current()
	if right == wrong || !strings.Contains(string(c.NewPolicy), `"gte"`) {
		t.Fatal("draft not replaced")
	}
	var list []Extraction
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/amendments", "", "", 200)), &list); err != nil || len(list) != 2 || list[1].Status != replaced {
		t.Fatalf("%+v %v", list, err)
	}
	// The earlier preview belongs to the replaced draft.
	if body := request(t, s, "alice", "GET", "/api/review", "", "", 200); strings.Contains(body, run.RunID) {
		t.Fatal("review offers a preview of another draft")
	}
	for _, commit := range []string{wrong, right} {
		body, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: commit})
		request(t, s, "alice", "POST", "/api/approve", "approve", string(body), 409)
	}
	// Either reading can return, as the same commit.
	o.model = func(in map[string]any) string { return strings.Replace(faithful(in), `"gte"`, `"gt"`, 1) }
	if read("three") != wrong {
		t.Fatal("first reading changed")
	}
	o.model = nil
	if read("four") != right {
		t.Fatal("second reading changed")
	}
	a.Close()
	a, s = openExtracting(t, dir, o)
	if a.current().CandidateCommit != right {
		t.Fatal("restart restored the replaced draft")
	}
	// A revised draft can be approved like any other.
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "run2", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/events", "", "", 200)
	// An approval that lands while another draft is being read wins.
	o.hold = make(chan struct{})
	request(t, s, "alice", "POST", "/api/amendments", "five", ask, 202)
	body, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: right})
	request(t, s, "alice", "POST", "/api/approve", "approve-right", string(body), 200)
	o.model = func(in map[string]any) string { return strings.Replace(faithful(in), `"gte"`, `"lte"`, 1) }
	close(o.hold)
	if e := settled(t, s); e.Status != agent.NeedsReview || !strings.Contains(e.Reason, "approved first") || a.current().CandidateCommit != right {
		t.Fatalf("%+v", e)
	}
}

func TestChangedArchiveBlocksApproval(t *testing.T) {
	dir := t.TempDir()
	o := &official{text: quote}
	a, s := openExtracting(t, dir, o)
	request(t, s, "alice", "POST", "/api/amendments", "one", ask, 202)
	e := settled(t, s)
	if err := os.WriteFile(string(a.archive)+"/"+e.Source, []byte(quote), 0600); err != nil {
		t.Fatal(err)
	}
	if body := request(t, s, "alice", "GET", "/api/review", "", "", 200); !strings.Contains(body, `"status":"blocked"`) {
		t.Fatal(body)
	}
}

func TestExtractionUnavailable(t *testing.T) {
	a, err := openMode(t, t.TempDir(), ModeLive, Live{Transport: &offline{}})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(a.Handler())
	defer s.Close()
	if got := request(t, s, "alice", "POST", "/api/amendments", "one", ask, 503); !strings.Contains(got, "OPENCODE_API_KEY") {
		t.Fatal(got)
	}
	r, err := openMode(t, t.TempDir(), ModeReplay, Live{})
	if err != nil {
		t.Fatal(err)
	}
	rs := httptest.NewServer(r.Handler())
	defer rs.Close()
	request(t, rs, "alice", "POST", "/api/amendments", "one", ask, 409)
	if got := strings.TrimSpace(request(t, rs, "alice", "GET", "/api/amendments", "", "", 200)); got != "[]" {
		t.Fatal(got)
	}
}
