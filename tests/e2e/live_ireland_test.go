package e2e

// TestLiveIreland exercises the live provider wiring once for the Irish
// amendment (T9.9), with real providers and only synthetic cases and public
// text:
//
//	Wellknown discovery and a FetchRouter corroboration of SI 401/2023 ->
//	a gov.ie freshness check and corroboration attempt -> a recorded
//	extraction attempt from the pinned historical release (stage 3a), then
//	live extraction from the fresh official HTML bytes through SubQ Savant
//	(stage 3b) -> candidate commit -> a fresh Sandcovery sandbox evaluated
//	through Keel, compared
//	with the offline evaluator -> simulated reviewer approval -> impact
//	apply and case review -> a reviewed English draft -> the live
//	workspace's own provenance view and a manual source check. Downstream
//	stages run only if extraction produces a reviewed candidate.
//
// It only runs on request, through scripts/credentials.py, and never in CI:
//
//	RIPPLE_LIVE_IRELAND=1 RIPPLE_LIVE_IRELAND_OUT=/tmp/opencode/live-ireland-manifest.json \
//	  python3 scripts/credentials.py run OPENCODE_API_KEY SANDCOVERY_API_KEY -- \
//	  go test -run TestLiveIreland ./tests/e2e -v -count=1 -timeout 30m
//
// Wellknown search and the FetchRouter tool are anonymous, so no Wellknown
// key is passed. RIPPLE_LIVE_IRELAND_OUT, when set, receives a scrubbed JSON
// manifest (0600): digests, counts, short sandbox IDs, provider call
// metadata, reply digests and fixed verdict tokens. Never copy arbitrary
// provider replies to the manifest or test logs.
//
// Stage 3b is retried at the verification-harness level only: up to three
// Extract calls are made, stopping at the first reviewed candidate. This is
// disclosed stochastic behaviour of the live model. Production Extract itself
// still makes at most one review attempt per call; the retry loop here does
// not change production code and adds no review inside a call.

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	keelsandbox "github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/httpapi"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
	"github.com/nrynss/ripple/internal/store"
	"golang.org/x/net/html"
)

// Keep only numeric accounting fields. Provider extensions to usage may
// contain arbitrary text and must never be copied to the manifest.
type liUsage struct {
	Input  *uint64  `json:"input_tokens,omitempty"`
	Output *uint64  `json:"output_tokens,omitempty"`
	Total  *uint64  `json:"total_tokens,omitempty"`
	Cost   *float64 `json:"cost,omitempty"`
}

type liCall struct {
	Stage       string   `json:"stage"`
	At          string   `json:"at"`
	Seconds     float64  `json:"seconds"`
	HTTP        int      `json:"http"`
	Model       string   `json:"model"`
	Response    string   `json:"response_id_sha256_prefix"`
	Usage       *liUsage `json:"usage,omitempty"`
	Reply       string   `json:"reply,omitempty"`
	ReplySHA256 string   `json:"reply_sha256,omitempty"`
}

// Keep only protocol tokens. In particular, never preserve arbitrary
// rejection text, reasoning blocks or a generated draft as a raw reply.
func liReplyToken(text string) string {
	switch text {
	case "RELEVANT", "IRRELEVANT", "UNCERTAIN", "UNSUPPORTED", "VERIFIED",
		"REJECT", "REJECT RELEVANCE", "REJECT CITATION", "REJECT DATE",
		"REJECT THRESHOLD", "REJECT EXCEPTION", "REJECT BASELINE", "REJECT OTHER":
		return text
	}
	return ""
}

func TestIrelandReceiptTokens(t *testing.T) {
	for _, text := range []string{"REJECT DATE", "VERIFIED", "UNSUPPORTED"} {
		if liReplyToken(text) != text {
			t.Fatal("lost verdict token")
		}
	}
	for _, text := range []string{"REJECT DATE extra", "VERIFIED\nSYN-IE-008", "untrusted", `{"version":"draft"}`} {
		if liReplyToken(text) != "" {
			t.Fatal("kept unrestricted model output")
		}
	}
}

// liExtractionAttempt records one agent.Client.Extract call at the harness
// level. For stage 3b several attempts may be recorded; production Extract
// itself makes at most one review attempt per call.
type liExtractionAttempt struct {
	Attempt                int      `json:"attempt"`
	Status                 string   `json:"status"`
	Stage                  string   `json:"stage"`
	Reason                 string   `json:"reason,omitempty"`
	CandidateSHA256        string   `json:"candidate_policy_sha256,omitempty"`
	ExpansionPassage       string   `json:"expansion_passage,omitempty"`
	ExpansionPassageSHA256 string   `json:"expansion_passage_sha256,omitempty"`
	ReviewReply            string   `json:"review_reply,omitempty"`
	ReviewReplySHA256      string   `json:"review_reply_sha256,omitempty"`
	Calls                  []liCall `json:"calls,omitempty"`
}

func liReviewReply(calls []liCall) (string, string) {
	for i := len(calls) - 1; i >= 0; i-- {
		if calls[i].Stage == "review" {
			return calls[i].Reply, calls[i].ReplySHA256
		}
	}
	return "", ""
}

func liMakeAttempt(attempt int, res agent.Result, calls []liCall) liExtractionAttempt {
	att := liExtractionAttempt{
		Attempt: attempt, Status: res.Status, Stage: res.Stage, Reason: res.Reason,
		Calls: append([]liCall(nil), calls...),
	}
	if res.Candidate != nil {
		if raw, err := json.Marshal(res.Candidate); err == nil {
			att.CandidateSHA256 = documents.Digest(raw)
		}
		att.ExpansionPassage = res.Candidate.Evidence["expansion"].Passage
		att.ExpansionPassageSHA256 = documents.Digest([]byte(att.ExpansionPassage))
	}
	att.ReviewReply, att.ReviewReplySHA256 = liReviewReply(calls)
	return att
}

// liModelTransport forwards model requests to the provider and fails the
// test if a prompt holds anything other than public input. Mirrors the
// recorder in internal/agent/live_test.go.
type liModelTransport struct {
	t     *testing.T
	calls []liCall
}

type liPublicInput struct {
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

func (r *liModelTransport) RoundTrip(req *http.Request) (*http.Response, error) {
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
	var in liPublicInput
	if err := json.Unmarshal([]byte(q.Input), &in); err != nil {
		return nil, err
	}
	key := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	if key == "" || bytes.Contains(body, []byte(key)) || bytes.Contains(body, []byte("SYN-")) {
		r.t.Fatal("live-ireland [extraction]: prompt holds private data")
	}
	// An official release may use these words itself. Nothing else may.
	in.Text = ""
	rest, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	for _, private := range []string{"household", "case_id", "decision", "reviewer"} {
		if bytes.Contains(rest, []byte(private)) || strings.Contains(q.Instructions, private) {
			r.t.Fatal("live-ireland [extraction]: prompt holds private data")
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
		r.t.Fatal("live-ireland [extraction]: unknown prompt")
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
		Usage *liUsage
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		got.Usage = nil
	}
	// Hash the message output only, excluding reasoning blocks.
	var parsed struct {
		Output []struct {
			Type    string
			Content []struct{ Type, Text string }
		}
	}
	var reply string
	if json.Unmarshal(raw, &parsed) == nil {
		for _, o := range parsed.Output {
			if o.Type == "message" {
				for _, p := range o.Content {
					reply += p.Text
				}
			}
		}
	}
	replyDigest := ""
	if reply != "" {
		replyDigest = documents.Digest([]byte(reply))
	}
	r.calls = append(r.calls, liCall{
		Stage: stage, At: start.UTC().Format(time.RFC3339),
		Seconds: time.Since(start).Seconds(), HTTP: res.StatusCode,
		Model: got.Model, Response: documents.Digest([]byte(got.ID))[:12], Usage: got.Usage,
		Reply: liReplyToken(reply), ReplySHA256: replyDigest,
	})
	return res, nil
}

// liRecordingTransport forwards anonymous discovery and tool requests and
// records only method, host, path and status. No request or response body is
// retained: these calls carry no credentials, but there is no reason to keep
// more than the receipt needs.
type liWestCall struct {
	Method string `json:"method"`
	Host   string `json:"host"`
	Path   string `json:"path"`
	Status int    `json:"status"`
}

type liRecordingTransport struct {
	calls []liWestCall
}

func (c *liRecordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	call := liWestCall{Method: req.Method, Host: req.URL.Host, Path: req.URL.Path}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		call.Status = res.StatusCode
	}
	c.calls = append(c.calls, call)
	return res, err
}

func (c *liRecordingTransport) count() int { return len(c.calls) }

// liLiveHTMLTransport is the custom test transport for stage 3b: it serves
// only the Irish listing (a minimal page linking the pinned slug) and the
// pinned release URL, with the exact HTML bytes retained from the stage 2
// freshness fetch. Anything else is an error, so the monitor can never
// reach the network through this transport.
type liLiveHTMLTransport struct {
	listing    string
	releaseURL string
	body       []byte
}

func (c liLiveHTMLTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var data []byte
	switch req.URL.String() {
	case monitor.Irish.Listing():
		data = []byte(c.listing)
	case c.releaseURL:
		data = c.body
	default:
		return nil, errors.New("live-html transport: unexpected destination")
	}
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(data)),
		ContentLength: int64(len(data)),
		Request:       req,
	}, nil
}

type liStage struct {
	Name       string            `json:"name"`
	Provenance string            `json:"provenance"`
	Inputs     map[string]string `json:"inputs,omitempty"`
	Outputs    map[string]string `json:"outputs,omitempty"`
	Provider   map[string]any    `json:"provider,omitempty"`
	Counts     map[string]int    `json:"counts,omitempty"`
	Detail     map[string]any    `json:"detail,omitempty"`
}

type liAttempt struct {
	Handle string `json:"handle"`
	Reason string `json:"reason"`
}

func liAttempts(attempts []discovery.Attempt) []liAttempt {
	out := make([]liAttempt, 0, len(attempts))
	for _, a := range attempts {
		out = append(out, liAttempt{Handle: a.Handle, Reason: a.Reason})
	}
	return out
}

type liDoH struct {
	URL             string `json:"url"`
	OfficialSHA256  string `json:"official_sha256,omitempty"`
	ExtractedSHA256 string `json:"extracted_text_sha256,omitempty"`
	Verdict         string `json:"verdict"`
	Reason          string `json:"reason,omitempty"`
	MatchSHA256     string `json:"match_sha256,omitempty"`
	RetrievedSHA256 string `json:"retrieved_sha256,omitempty"`
	MatchedWords    int    `json:"matched_words,omitempty"`
	HTTPStatus      int    `json:"http_status,omitempty"`
}

type liWellknown struct {
	DiscoveryAttempts   []liAttempt  `json:"discovery_attempts"`
	VerifyAttempts      []liAttempt  `json:"verify_attempts,omitempty"`
	SelectedHandle      string       `json:"selected_handle,omitempty"`
	SelectedRecordID    string       `json:"selected_record_id,omitempty"`
	EndpointHost        string       `json:"selected_endpoint_host,omitempty"`
	Tool                string       `json:"tool,omitempty"`
	SI401MatchSHA256    string       `json:"si401_match_sha256,omitempty"`
	SI401OfficialSHA256 string       `json:"si401_official_sha256,omitempty"`
	DoH                 liDoH        `json:"doh_release"`
	Requests            []liWestCall `json:"requests,omitempty"`
}

type liModel struct {
	Name  string   `json:"name"`
	Calls []liCall `json:"calls"`
}

type liManifest struct {
	Date       string         `json:"date"`
	Stages     []liStage      `json:"stages"`
	Wellknown  liWellknown    `json:"wellknown"`
	Model      liModel        `json:"model"`
	Sandcovery map[string]any `json:"sandcovery,omitempty"`
	Counts     map[string]any `json:"counts,omitempty"`
	Cleanup    map[string]any `json:"cleanup,omitempty"`
}

func liCheck(t *testing.T, stage string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("live-ireland [%s]: %v", stage, err)
	}
}

func liAssert(t *testing.T, stage string, cond bool, format string, args ...any) {
	t.Helper()
	if !cond {
		t.Fatalf("live-ireland [%s]: %s", stage, fmt.Sprintf(format, args...))
	}
}

func TestIrelandShortID(t *testing.T) {
	for _, id := range []string{"", "a", "ab", "abc", "abcd", "abcde", "abcdef"} {
		if liShortID(id) != "…" {
			t.Fatal("short sandbox ID was not withheld")
		}
	}
	if liShortID("123456789_abcd") != "1234…9_abcd" {
		t.Fatal("sandbox ID prefix and suffix overlap")
	}
}

func liShortID(id string) string {
	if len(id) <= 6 {
		return "…"
	}
	if len(id) <= 12 {
		return id[:3] + "…" + id[len(id)-3:]
	}
	if i := strings.Index(id, "_"); i > 0 && i < 10 && i+1 < len(id)-6 {
		return id[:i+1] + "…" + id[len(id)-6:]
	}
	return id[:4] + "…" + id[len(id)-6:]
}

func liCounts(m map[policy.Group]int) map[string]int {
	out := map[string]int{}
	for g, n := range m {
		out[string(g)] = n
	}
	return out
}

// liLiveCount lists sandboxes created in the last day and counts live ones.
func liLiveCount(t *testing.T, stage string, p *impact.Sandcovery) int {
	t.Helper()
	records, err := p.Sandboxes(t.Context(), time.Now().Add(-24*time.Hour))
	liCheck(t, stage, err)
	n := 0
	for _, rec := range records {
		if rec.Live() {
			n++
		}
	}
	return n
}

// liSandboxEvidence reads one provider record directly and keeps only the
// allowlisted lifecycle and usage fields, with a shortened ID, mirroring
// the evidence helper in internal/impact/live_test.go.
func liSandboxEvidence(t *testing.T, stage, apiKey, id string) map[string]any {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
		"https://www.sandcovery.com/api/v1/sandboxes/"+id, nil)
	liCheck(t, stage, err)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	client := &http.Client{
		Transport:     http.DefaultTransport,
		Timeout:       30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	liCheck(t, stage, err)
	defer resp.Body.Close()
	var all map[string]any
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&all) != nil {
		t.Fatalf("live-ireland [%s]: provider record unavailable (HTTP %d)", stage, resp.StatusCode)
	}
	kept := map[string]any{}
	for _, name := range []string{"status", "end_reason", "created_at", "started_at", "ended_at", "expires_at", "ttl_seconds", "vcpu", "memory_mib", "provider", "slug", "cost"} {
		if v, ok := all[name]; ok && v != nil {
			kept[name] = v
		}
	}
	kept["id_short"] = liShortID(id)
	liAssert(t, stage, kept["status"] == "destroyed", "provider did not confirm sandbox destruction (status %v)", kept["status"])
	return kept
}

// liVerifyIEKey reconciles a comparison against the independent Irish answer
// key, by case ID.
func liVerifyIEKey(t *testing.T, stage string, c *policy.Comparison) {
	t.Helper()
	key, err := os.ReadFile("../../testdata/cases/ireland/answers.json")
	liCheck(t, stage, err)
	var rows []struct {
		ID        string
		Old, New  policy.Verdict
		Group     policy.Group
		Synthetic bool
	}
	liCheck(t, stage, json.Unmarshal(key, &rows))
	index := map[string]policy.Change{}
	for _, v := range c.Changes {
		index[v.ID] = v
	}
	liAssert(t, stage, len(rows) == 200 && len(c.Changes) == len(rows), "unexpected caseload size")
	for _, r := range rows {
		v, ok := index[r.ID]
		liAssert(t, stage, ok && r.Synthetic && v.Old.Verdict == r.Old && v.New.Verdict == r.New && v.Group == r.Group,
			"answer mismatch for %s", r.ID)
		delete(index, r.ID)
	}
	liAssert(t, stage, len(index) == 0, "comparison holds unknown cases")
}

func liViewDigest(t *testing.T, v liWorkspaceView) string {
	t.Helper()
	raw, err := json.Marshal(v)
	liCheck(t, "in-product-provenance", err)
	return digest(raw)
}

func liQuoted(archive documents.Archive, e policy.Evidence) error {
	b, err := archive.Read(e.SourceSHA256)
	if err != nil || !strings.Contains(string(b), e.Passage) {
		return history.ErrPreview
	}
	return nil
}

func liHTMLQuoted(ctx context.Context, m *monitor.Monitor, archive documents.Archive, e policy.Evidence) error {
	d, err := m.Find(ctx, e.SourceSHA256)
	if err != nil || d.URL != e.Location {
		return history.ErrPreview
	}
	text, err := m.VerifiedPassage(d, archive)
	if err != nil || e.Passage == "" || !strings.Contains(text, e.Passage) {
		return history.ErrPreview
	}
	return nil
}

func TestIrelandHTMLCitation(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	url, err := monitor.Irish.DocumentURL("card-expansion")
	if err != nil {
		t.Fatal(err)
	}
	body := []byte(`<h1>Expansion</h1><li>Published on: <time datetime="2023-08-11T00:00:00Z">11 August 2023</time></li>
	<div class="rich-text">children aged <strong>under 8</strong> in Ireland</div><footer>outside release</footer>`)
	m, err := monitor.New(ctx, monitor.Config{
		DB: db, Directory: dir, Replay: true, Source: monitor.Irish,
		Transport: liLiveHTMLTransport{listing: `<a href="/en/department-of-health/press-releases/card-expansion/">Release</a>`, releaseURL: url, body: body},
		Clock:     func() time.Time { return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	e := policy.Evidence{SourceSHA256: documents.Digest(body), Location: url, Passage: "children aged under 8 in Ireland"}
	archive := documents.Archive(dir)
	if liHTMLQuoted(ctx, m, archive, e) != nil || liQuoted(archive, e) == nil {
		t.Fatal("only verified monitor text should match a quotation spanning markup")
	}
	for _, field := range []string{"location", "passage", "digest"} {
		bad := e
		switch field {
		case "location":
			bad.Location += "?other"
		case "passage":
			bad.Passage = "outside release"
		case "digest":
			bad.SourceSHA256 = documents.Digest(nil)
		}
		if liHTMLQuoted(ctx, m, archive, bad) != history.ErrPreview {
			t.Errorf("accepted wrong %s", field)
		}
	}
}

func liNormalize(s string) string { return strings.Join(strings.Fields(s), " ") }

// liArticle2Clause reads the cited SI 401/2023 Article 2 text and checks it
// against a fresh direct fetch of the official order, mirroring the helper
// in internal/discovery/live_test.go. It returns the clause and the digest
// of the fresh official bytes.
func liArticle2Clause(t *testing.T) (string, string) {
	t.Helper()
	const stage = "wellknown-si401-freshness"
	const base = "../../testdata/policy/ireland/"
	b, err := os.ReadFile(base + "evidence.json")
	liCheck(t, stage, err)
	var ev struct {
		Versions []struct {
			Citations []struct{ Source, Location, Excerpt string }
		}
	}
	liCheck(t, stage, json.Unmarshal(b, &ev))
	var clause string
	for _, version := range ev.Versions {
		for _, c := range version.Citations {
			if c.Source == "si-2023-401" && c.Location == "Article 2" {
				clause = c.Excerpt
			}
		}
	}
	client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(discovery.IrishOrderURL)
	liCheck(t, stage, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	liCheck(t, stage, err)
	liAssert(t, stage, resp.StatusCode == 200 && len(body) < 1<<20, "official order unavailable (HTTP %d)", resp.StatusCode)
	archived, err := os.ReadFile(base + "si-2023-401.html")
	liCheck(t, stage, err)
	liAssert(t, stage, bytes.Equal(body, archived), "fresh official order differs from the archived bytes; review before verifying")
	tree, err := html.Parse(bytes.NewReader(body))
	liCheck(t, stage, err)
	var text strings.Builder
	for n := range tree.Descendants() {
		if n.Type == html.TextNode && n.Parent.Data != "script" && n.Parent.Data != "style" {
			text.WriteString(n.Data)
		}
	}
	liAssert(t, stage, clause != "" && strings.Contains(liNormalize(text.String()), clause), "Article 2 missing from the official order")
	return clause, documents.Digest(body)
}

// liWorkspaceView is the subset of the live workspace view this trace checks.
type liSchemeInfo struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Jurisdiction   string `json:"jurisdiction"`
	EvaluationDate string `json:"evaluation_date"`
}

type liGap struct {
	Capability string `json:"capability"`
	Reason     string `json:"reason"`
}

type liWorkspaceView struct {
	Mode           string         `json:"mode"`
	Scheme         string         `json:"scheme"`
	Name           string         `json:"name"`
	Jurisdiction   string         `json:"jurisdiction"`
	EvaluationDate string         `json:"evaluation_date"`
	Schemes        []liSchemeInfo `json:"schemes"`
	Amendment      bool           `json:"amendment"`
	Approved       bool           `json:"approved"`
	Unavailable    []liGap        `json:"unavailable"`
}

type liMonitorCheck struct {
	Outcome   string `json:"outcome"`
	Listed    int    `json:"listed"`
	Found     int    `json:"found"`
	Failed    int    `json:"failed"`
	Remaining int    `json:"remaining"`
}

type liMonitorView struct {
	Mode         string          `json:"mode"`
	EverySeconds int             `json:"every_seconds"`
	LastCheck    *liMonitorCheck `json:"last_check"`
}

func TestLiveIreland(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_IRELAND") != "1" || strings.TrimSpace(os.Getenv("OPENCODE_API_KEY")) == "" || strings.TrimSpace(os.Getenv("SANDCOVERY_API_KEY")) == "" {
		t.Skip("set RIPPLE_LIVE_IRELAND=1 with OPENCODE_API_KEY and SANDCOVERY_API_KEY to run the live Ireland trace")
	}
	ctx := t.Context()
	mft := &liManifest{Date: time.Now().UTC().Format(time.RFC3339)}
	outPath := os.Getenv("RIPPLE_LIVE_IRELAND_OUT")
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
		if err := os.Chmod(outPath, 0o600); err != nil {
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
	addStage := func(s liStage) {
		mft.Stages = append(mft.Stages, s)
		t.Logf("live-ireland stage %s (%s) ok", s.Name, s.Provenance)
	}

	schemes, err := scheme.Builtin()
	liCheck(t, "scheme", err)
	ieScheme, err := schemes.Get(scheme.Ireland)
	liCheck(t, "scheme", err)
	rec, err := ieScheme.Recording()
	liCheck(t, "scheme", err)
	rule, err := policy.Parse(rec.Rule)
	liCheck(t, "scheme", err)
	pinnedDigest := documents.Digest(rec.Source)
	liAssert(t, "scheme", pinnedDigest == "5d87d184431599270711ef4805689ef1e76dfe9498fb096bf5e277e7505ac3b2",
		"pinned excerpt digest differs from the scheme pin")

	// Stage 0: build the evaluator that the sandbox will run.
	binPath := filepath.Join(t.TempDir(), impact.EvaluatorFile)
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-o", binPath, "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live-ireland [build-evaluator]: %v %s", err, b)
	}
	evaluator, err := os.ReadFile(binPath)
	liCheck(t, "build-evaluator", err)
	evaluatorDigest := digest(evaluator)
	addStage(liStage{Name: "build-evaluator", Provenance: "local-build",
		Outputs: map[string]string{"evaluator_sha256": evaluatorDigest}})

	// Stage 1: Wellknown discovery, freshness and a required SI 401 match.
	// The trusted pin below is the same one VerifyRelease applies internally
	// (see docs/discovery.md); the explicit Resolve records the discovery
	// attempts before the invocation is checked against the official text.
	west := &liRecordingTransport{}
	resolver := discovery.Resolver{
		Trusted:   []discovery.Provider{{Capability: discovery.Retrieve, Handle: "fetch-router", Endpoint: "https://fetchrouter.dev/mcp", Tool: "fetch_page"}},
		Transport: west,
	}
	clause, officialSHA := liArticle2Clause(t)
	disc := resolver.Resolve(ctx, discovery.Retrieve)
	mft.Wellknown.DiscoveryAttempts = liAttempts(disc.Attempts)
	if disc.Selected == nil {
		t.Fatalf("live-ireland [wellknown-discovery]: no provider selected (fallback %q, attempts %+v)", disc.Fallback, disc.Attempts)
	}
	mft.Wellknown.SelectedHandle = disc.Selected.Handle
	mft.Wellknown.SelectedRecordID = disc.Selected.RecordID
	mft.Wellknown.Tool = disc.Selected.Tool
	if u, err := url.Parse(disc.Selected.Endpoint); err == nil {
		mft.Wellknown.EndpointHost = u.Host
	}
	si := resolver.VerifyRelease(ctx, discovery.IrishOrderURL, clause)
	mft.Wellknown.VerifyAttempts = liAttempts(si.Attempts)
	mft.Wellknown.SI401MatchSHA256 = si.MatchSHA256
	mft.Wellknown.SI401OfficialSHA256 = officialSHA
	mft.Wellknown.Requests = append(mft.Wellknown.Requests, west.calls...)
	liAssert(t, "wellknown-si401", si.Fallback == "" && si.Selected != nil &&
		si.MatchSHA256 == documents.Digest([]byte(clause)) &&
		si.MatchedWords == len(strings.Fields(clause)),
		"SI 401 corroboration did not match (fallback %q, matched %d words, attempts %+v)",
		si.Fallback, si.MatchedWords, si.Attempts)
	addStage(liStage{
		Name: "wellknown-si401", Provenance: "live-wellknown",
		Inputs:  map[string]string{"official_url": discovery.IrishOrderURL},
		Outputs: map[string]string{"official_sha256": officialSHA, "match_sha256": si.MatchSHA256, "retrieved_sha256": si.RetrievedSHA256},
		Provider: map[string]any{
			"handle": si.Selected.Handle, "record_id": si.Selected.RecordID,
			"endpoint_host": mft.Wellknown.EndpointHost, "tool": si.Selected.Tool,
			"matched_words": si.MatchedWords,
		},
	})

	// Stage 2: the gov.ie release. A direct HTTP/1.1 fetch with the Irish
	// source's browser user agent is the freshness check. Corroboration is
	// recorded either way: a labelled direct-official fallback does not fail
	// the trace, because the SI 401 match above already qualifies the
	// Wellknown bullet. A freshness failure is recorded the same way.
	const dohSlug = "minister-for-health-encourages-families-to-register-for-free-gp-care-for-children-aged-6-and-7"
	dohURL, err := monitor.Irish.DocumentURL(dohSlug)
	liCheck(t, "doh-freshness", err)
	doh := liDoH{URL: dohURL, Verdict: "freshness_blocked"}
	if !monitor.Irish.Canonical(dohSlug, dohURL) {
		t.Fatalf("live-ireland [doh-freshness]: pinned release URL is not canonical")
	}
	var extracted string
	var dohBody []byte
	func() {
		dt, ok := http.DefaultTransport.(*http.Transport)
		if !ok {
			doh.Reason = "default transport is not an HTTP transport clone source"
			return
		}
		clone := dt.Clone()
		clone.TLSNextProto = make(map[string]func(string, *tls.Conn) http.RoundTripper)
		clone.ForceAttemptHTTP2 = false
		if clone.TLSClientConfig == nil {
			clone.TLSClientConfig = &tls.Config{}
		}
		clone.TLSClientConfig.NextProtos = []string{"http/1.1"}
		client := &http.Client{Transport: clone, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, dohURL, nil)
		if err != nil {
			doh.Reason = "freshness request could not be built"
			return
		}
		req.Header.Set("User-Agent", monitor.Irish.UserAgent())
		resp, err := client.Do(req)
		if err != nil {
			doh.Reason = "freshness fetch failed before a response"
			return
		}
		defer resp.Body.Close()
		doh.HTTPStatus = resp.StatusCode
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			doh.Reason = "freshness fetch body could not be read"
			return
		}
		doh.OfficialSHA256 = documents.Digest(body)
		dohBody = bytes.Clone(body)
		if resp.StatusCode != http.StatusOK {
			doh.Reason = fmt.Sprintf("freshness fetch answered HTTP %d", resp.StatusCode)
			return
		}
		text, _, err := monitor.Irish.Passage(dohSlug, body, false)
		if err != nil {
			doh.Reason = "extracted text could not be read from the fresh page"
			return
		}
		extracted = text
		doh.ExtractedSHA256 = documents.Digest([]byte(text))
		if passage := rule.Evidence["expansion"].Passage; passage == "" || !strings.Contains(liNormalize(text), liNormalize(passage)) {
			doh.Reason = "expansion passage not present in the extracted release text"
		}
	}()
	if extracted != "" {
		trimmed := extracted
		const anchor = "Minister for Health Stephen Donnelly today announced"
		if i := strings.Index(extracted, anchor); i >= 0 {
			trimmed = extracted[i:]
		}
		vr := resolver.VerifyRelease(ctx, dohURL, trimmed)
		if vr.Fallback == "" && vr.Selected != nil && vr.MatchSHA256 != "" {
			// Recompute the window digests VerifyRelease semantics can
			// produce (32-word windows starting at word 0) and require the
			// reported match to be one of them.
			words := strings.Fields(trimmed)
			matched := false
			for i := 0; i+32 <= len(words) && i < 8*32; i += 32 {
				if documents.Digest([]byte(strings.Join(words[i:i+32], " "))) == vr.MatchSHA256 {
					matched = true
				}
			}
			liAssert(t, "wellknown-doh", matched && vr.MatchedWords == 32 && vr.RetrievedSHA256 != "",
				"gov.ie match digest is not a 32-word window digest of the official text")
			doh.Verdict = "matched"
			doh.MatchSHA256 = vr.MatchSHA256
			doh.RetrievedSHA256 = vr.RetrievedSHA256
			doh.MatchedWords = vr.MatchedWords
			// Keep any freshness note (for example a missing expansion
			// passage) alongside the matched verdict.
		} else {
			liAssert(t, "wellknown-doh", vr.MatchedWords == 0 && vr.MatchSHA256 == "",
				"gov.ie fallback advertised a match")
			doh.Verdict = "fallback"
			reason := vr.Fallback
			if reason == "" {
				reason = discovery.DirectRetrieval
			}
			if len(vr.Attempts) > 0 && vr.Attempts[len(vr.Attempts)-1].Reason != "" {
				reason += ": " + vr.Attempts[len(vr.Attempts)-1].Reason
			}
			if doh.Reason != "" {
				reason = doh.Reason + "; corroboration " + reason
			}
			doh.Reason = reason
		}
	}
	mft.Wellknown.DoH = doh
	mft.Wellknown.Requests = west.calls
	addStage(liStage{
		Name: "wellknown-doh-freshness", Provenance: "live-official+live-wellknown",
		Inputs:  map[string]string{"official_url": dohURL},
		Outputs: map[string]string{"official_sha256": doh.OfficialSHA256, "extracted_text_sha256": doh.ExtractedSHA256, "match_sha256": doh.MatchSHA256, "retrieved_sha256": doh.RetrievedSHA256},
		Detail: map[string]any{
			"verdict": doh.Verdict, "reason": doh.Reason, "http_status": doh.HTTPStatus,
			"matched_words": doh.MatchedWords,
		},
	})

	// Stage 3a: extraction attempt from the pinned historical release,
	// recorded without failing the trace. The pinned text is the
	// pdftotext-layout plain text, whose internal line breaks make a
	// verbatim model quotation spanning them impossible as a byte
	// substring; the earlier runs were refused with "invalid citation".
	// If this attempt unexpectedly yields a reviewed candidate matching
	// the reviewed rule, it is selected downstream and stage 3b is not run.
	histDir := t.TempDir()
	histDB, err := store.Open(ctx, filepath.Join(histDir, "operations.sqlite"))
	liCheck(t, "historical-source", err)
	t.Cleanup(func() { histDB.Close() })
	histMon, err := monitor.New(ctx, monitor.Config{
		DB: histDB, Directory: histDir, Replay: true,
		Transport: rec.Transport, Clock: rec.Clock, Source: ieScheme.Source(),
	})
	liCheck(t, "historical-source", err)
	docs, err := histMon.Refresh(ctx)
	liCheck(t, "historical-source", err)
	liAssert(t, "historical-source", len(docs) == 1, "expected one replay document, got %d", len(docs))
	excerptDigest := docs[0].SHA256
	liAssert(t, "historical-source", excerptDigest == pinnedDigest, "unexpected excerpt digest")

	modelTransport3a := &liModelTransport{t: t}
	client3a := agent.Client{
		Instructions: ieScheme.Instructions(), LiveUseVerified: true,
		APIKey: os.Getenv("OPENCODE_API_KEY"), Transport: modelTransport3a,
		Archive: documents.Archive(histDir),
	}
	exCtx3a, cancelExtract3a := context.WithTimeout(ctx, 20*time.Minute)
	res3a := client3a.Extract(exCtx3a, histMon, excerptDigest, "")
	cancelExtract3a()
	calls3a := append([]liCall(nil), modelTransport3a.calls...)
	mft.Model = liModel{Name: agent.Model, Calls: append([]liCall(nil), calls3a...)}

	var selected agent.Result
	var htmlMonitor *monitor.Monitor
	var selectedSourceDigest, selectedDir, selectedProvenance string
	usable3a := res3a.Status == agent.Reviewed && res3a.Candidate != nil &&
		reflect.DeepEqual(res3a.Candidate.Expression, rule.Expression) &&
		res3a.Candidate.EffectiveFrom == rule.EffectiveFrom &&
		res3a.Candidate.Evidence["expansion"].SourceSHA256 == pinnedDigest
	// Stage 3a is exactly one attempt: it is recorded as-is and never retried.
	attempt3a := liMakeAttempt(1, res3a, calls3a)
	detail3a := map[string]any{
		"source":     "pinned-txt historical release",
		"model_call": "live",
		"status":     res3a.Status,
		"stage":      res3a.Stage,
		"reason":     res3a.Reason,
		"attempts":   []liExtractionAttempt{attempt3a},
	}
	if attempt3a.ReviewReply != "" {
		detail3a["review_reply"] = attempt3a.ReviewReply
		detail3a["review_reply_sha256"] = attempt3a.ReviewReplySHA256
	}
	outputs3a := map[string]string{"excerpt_sha256": excerptDigest}
	if res3a.Candidate != nil {
		if raw3a, err := json.Marshal(res3a.Candidate); err == nil {
			outputs3a["candidate_policy_sha256"] = documents.Digest(raw3a)
		}
		detail3a["expansion_passage"] = res3a.Candidate.Evidence["expansion"].Passage
		outputs3a["expansion_passage_sha256"] = documents.Digest([]byte(res3a.Candidate.Evidence["expansion"].Passage))
	}
	if usable3a {
		selected, selectedSourceDigest, selectedDir, selectedProvenance = res3a, pinnedDigest, histDir, "historical"
		detail3a["outcome"] = "reviewed_usable_selected"
	} else {
		detail3a["outcome"] = "refused_not_selected"
		if res3a.Status == agent.Reviewed {
			detail3a["note"] = "reviewed candidate did not match the reviewed rule expression, effective date or pinned source; not selected"
		}
	}
	addStage(liStage{
		Name: "extraction-3a-pinned-txt", Provenance: "historical",
		Inputs:  map[string]string{"excerpt_sha256": excerptDigest, "source_kind": "pinned-txt"},
		Outputs: outputs3a,
		Provider: map[string]any{
			"model": agent.Model,
			"calls": calls3a,
		},
		Detail: detail3a,
	})

	// Stage 3b: asserting extraction from the live official HTML bytes
	// retained in stage 2. The monitor text for this source is the Irish
	// Passage extraction (whitespace-normalised), which does not have the
	// pinned-txt line-break defect. The passage may differ from the
	// reviewed rule's passage, so only the expression, effective date and
	// expansion source digest are asserted, never full-policy equality.
	// Up to three harness-level attempts are made (see the file header):
	// the live model is stochastic, a refusal is recorded per attempt, and
	// the first reviewed candidate, if any, is used downstream.
	if !usable3a {
		if len(dohBody) == 0 || doh.OfficialSHA256 == "" || extracted == "" {
			mft.Stages = append(mft.Stages, liStage{
				Name: "extraction-3b-live-html", Provenance: "live-official-html",
				Detail: map[string]any{
					"source": "live official HTML", "model_call": "live",
					"outcome": "blocked", "status": "", "stage": "",
					"reason": "stage 2 freshness fetch did not retain usable HTML and extracted text",
				},
			})
			t.Fatal("live-ireland [extraction-live-html]: no usable HTML/text retained from the stage 2 freshness fetch")
		}
		htmlDigest := doh.OfficialSHA256
		liAssert(t, "extraction-live-html-source", htmlDigest == documents.Digest(dohBody),
			"retained HTML bytes digest differs from the stage 2 freshness digest")
		liveDir := t.TempDir()
		liveDB, err := store.Open(ctx, filepath.Join(liveDir, "operations.sqlite"))
		liCheck(t, "extraction-live-html-source", err)
		t.Cleanup(func() { liveDB.Close() })
		liveClock := func() time.Time { return time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) }
		liveMon, err := monitor.New(ctx, monitor.Config{
			DB: liveDB, Directory: liveDir, Replay: true,
			Transport: liLiveHTMLTransport{
				listing:    `<html><body><a href="/en/department-of-health/press-releases/` + dohSlug + `/">Press release</a></body></html>`,
				releaseURL: dohURL,
				body:       dohBody,
			},
			Clock: liveClock, Source: monitor.Irish,
		})
		liCheck(t, "extraction-live-html-source", err)
		liveDocs, err := liveMon.Refresh(ctx)
		liCheck(t, "extraction-live-html-source", err)
		liAssert(t, "extraction-live-html-source", len(liveDocs) == 1 && liveDocs[0].Status == monitor.Pending &&
			liveDocs[0].ID == dohSlug && liveDocs[0].URL == dohURL && liveDocs[0].SHA256 == htmlDigest,
			"expected one pending live-HTML document for the pinned slug, got %+v", liveDocs)
		liAssert(t, "extraction-live-html-source",
			strings.Contains(liNormalize(liveDocs[0].Text), liNormalize(rule.Evidence["expansion"].Passage)),
			"monitor text does not contain the reviewed expansion passage (normalised)")

		// Harness-level retry loop, disclosed in the manifest and the doc:
		// each iteration is one Extract call with a fresh session inside
		// Extract. Production Extract makes at most one review attempt per
		// call; this loop adds no review inside a call.
		const maxAttempts3b = 3
		var attempts3b []liExtractionAttempt
		var calls3bAll []liCall
		var res3b agent.Result
		selectedAttempt := 0
		for attempt := 1; attempt <= maxAttempts3b; attempt++ {
			modelTransport3b := &liModelTransport{t: t}
			client3b := agent.Client{
				Instructions: ieScheme.Instructions(), LiveUseVerified: true,
				APIKey: os.Getenv("OPENCODE_API_KEY"), Transport: modelTransport3b,
				Archive: documents.Archive(liveDir),
			}
			exCtx3b, cancelExtract3b := context.WithTimeout(ctx, 20*time.Minute)
			res := client3b.Extract(exCtx3b, liveMon, htmlDigest, "")
			cancelExtract3b()
			calls := append([]liCall(nil), modelTransport3b.calls...)
			calls3bAll = append(calls3bAll, calls...)
			mft.Model.Calls = append(mft.Model.Calls, calls...)
			attempts3b = append(attempts3b, liMakeAttempt(attempt, res, calls))
			res3b = res
			if res.Status == agent.Reviewed && res.Candidate != nil {
				selectedAttempt = attempt
				break
			}
		}

		detail3b := map[string]any{
			"source":           "live official HTML",
			"model_call":       "live",
			"status":           res3b.Status,
			"stage":            res3b.Stage,
			"reason":           res3b.Reason,
			"attempt_count":    len(attempts3b),
			"max_attempts":     maxAttempts3b,
			"retry_disclosure": "verification-harness retry loop only: production Extract makes at most one review attempt per call; each attempt here is one fresh Extract call (fresh session inside Extract)",
			"attempts":         attempts3b,
		}
		if len(attempts3b) > 0 {
			lastAttempt := attempts3b[len(attempts3b)-1]
			if lastAttempt.ReviewReply != "" {
				detail3b["review_reply"] = lastAttempt.ReviewReply
				detail3b["review_reply_sha256"] = lastAttempt.ReviewReplySHA256
			}
		}
		outputs3b := map[string]string{
			"html_sha256":             htmlDigest,
			"extracted_text_sha256":   documents.Digest([]byte(liveDocs[0].Text)),
			"official_url":            dohURL,
			"stage2_official_sha256":  doh.OfficialSHA256,
			"stage2_extracted_sha256": doh.ExtractedSHA256,
		}
		if res3b.Candidate != nil {
			if raw3b, err := json.Marshal(res3b.Candidate); err == nil {
				outputs3b["candidate_policy_sha256"] = documents.Digest(raw3b)
			}
			detail3b["expansion_passage"] = res3b.Candidate.Evidence["expansion"].Passage
			outputs3b["expansion_passage_sha256"] = documents.Digest([]byte(res3b.Candidate.Evidence["expansion"].Passage))
		}
		if selectedAttempt > 0 {
			detail3b["outcome"] = "reviewed"
			detail3b["selected_attempt"] = selectedAttempt
		} else {
			detail3b["outcome"] = "refused_all_attempts"
		}
		// Record every attempt before any assert below, so a refusal or a
		// mismatch is preserved in the manifest written by the deferred
		// flush even though the test then stops here.
		mft.Stages = append(mft.Stages, liStage{
			Name: "extraction-3b-live-html", Provenance: "live-official-html",
			Inputs:  map[string]string{"source_sha256": htmlDigest, "source_kind": "live-official-html", "official_url": dohURL},
			Outputs: outputs3b,
			Provider: map[string]any{
				"model": agent.Model,
				"calls": calls3bAll,
			},
			Detail: detail3b,
		})
		if selectedAttempt == 0 {
			var summary strings.Builder
			for _, att := range attempts3b {
				fmt.Fprintf(&summary, " attempt %d: status %q stage %q reason %q review_reply_sha256 %s candidate_policy_sha256 %s;",
					att.Attempt, att.Status, att.Stage, att.Reason, att.ReviewReplySHA256, att.CandidateSHA256)
			}
			t.Fatalf("live-ireland [extraction-live-html]: all %d attempts refused at extraction gate:%s", len(attempts3b), summary.String())
		}
		liAssert(t, "extraction-live-html", reflect.DeepEqual(res3b.Candidate.Expression, rule.Expression),
			"extracted expression differs from the reviewed IE rule expression")
		liAssert(t, "extraction-live-html", res3b.Candidate.EffectiveFrom == "2023-08-11",
			"extracted effective_from %q, want 2023-08-11", res3b.Candidate.EffectiveFrom)
		liAssert(t, "extraction-live-html", res3b.Candidate.Evidence["expansion"].SourceSHA256 == htmlDigest,
			"expansion evidence does not cite the live HTML digest")
		htmlMonitor = liveMon
		selected, selectedSourceDigest, selectedDir, selectedProvenance = res3b, htmlDigest, liveDir, "live-official-html"
		t.Logf("live-ireland stage extraction-3b-live-html (live-official-html) ok")
	} else {
		mft.Stages = append(mft.Stages, liStage{
			Name: "extraction-3b-live-html", Provenance: "live-official-html",
			Detail: map[string]any{
				"source": "live official HTML", "model_call": "not_run",
				"outcome": "not_run_pinned_txt_selected",
			},
		})
	}
	candidateJSON, err := json.Marshal(selected.Candidate)
	liCheck(t, "extraction", err)
	candidateDigest := documents.Digest(candidateJSON)

	// Stage 4: commit the candidate beside the baseline.
	hist, err := history.Open(ctx, filepath.Join(t.TempDir(), "policy.doltlite"))
	liCheck(t, "candidate-commit", err)
	t.Cleanup(func() { hist.Close() })
	hist.Trust(ieScheme.ID, ieScheme.SuiteSHA256)
	base, err := hist.Seed(ctx, ieScheme.ID, ieScheme.Baseline)
	liCheck(t, "candidate-commit", err)
	cand, err := hist.Propose(ctx, ieScheme.ID, base, selectedSourceDigest, *selected.Candidate, ieScheme.Tests)
	liCheck(t, "candidate-commit", err)
	committedDigest := digest(cand.NewPolicy)
	liAssert(t, "candidate-commit", committedDigest == candidateDigest,
		"committed policy digest differs from extraction (%s vs %s)", committedDigest, candidateDigest)
	addStage(liStage{
		Name: "candidate-commit", Provenance: selectedProvenance,
		Inputs:  map[string]string{"source_sha256": selectedSourceDigest, "candidate_policy_sha256": candidateDigest},
		Outputs: map[string]string{"base_commit": cand.BaseCommit, "candidate_commit": cand.CandidateCommit},
	})

	inputs := evalrun.Inputs{
		evalrun.SchemeFile: ieScheme.Manifest, evalrun.OldPolicyFile: cand.OldPolicy,
		evalrun.NewPolicyFile: cand.NewPolicy, evalrun.TestsFile: cand.Tests,
		evalrun.CasesFile: ieScheme.Cases,
	}
	pins := map[string]string{impact.EvaluatorFile: evaluatorDigest}
	for name, data := range inputs {
		pins[name] = digest(data)
	}

	opsDB, err := store.Open(ctx, filepath.Join(t.TempDir(), "operations.sqlite"))
	liCheck(t, "sandbox-preflight", err)
	t.Cleanup(func() { opsDB.Close() })
	provider, err := impact.NewSandcoveryProvider(sandcovery.Config{APIKey: os.Getenv("SANDCOVERY_API_KEY")})
	liCheck(t, "sandbox-preflight", err)
	var created []string
	t.Cleanup(func() {
		for _, id := range created {
			cctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			exists, err := provider.Inspect(cctx, id)
			if err != nil && !errors.Is(err, keelsandbox.ErrNotFound) {
				t.Errorf("live-ireland [cleanup]: inspect sandbox: %v", err)
			}
			if exists {
				if err := provider.Destroy(cctx, id); err != nil {
					t.Errorf("live-ireland [cleanup]: destroy sandbox: %v", err)
				}
			}
			cancel()
		}
	})
	runner := &impact.Runner{DB: opsDB, Provider: provider}
	if n := liLiveCount(t, "sandbox-preflight", provider); n != 0 {
		t.Fatalf("live-ireland [sandbox-preflight]: %d sandboxes are already running", n)
	}

	// Stage 5: one fresh live sandbox evaluation through Keel, compared with
	// the offline evaluator on identical pinned inputs.
	runID := "live-ireland-" + time.Now().UTC().Format("20060102T150405")
	w := impact.Workload{
		ID: runID, BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
		Evaluator: evaluator, Inputs: inputs, SHA256: pins,
	}
	rctx, cancelRun := context.WithTimeout(ctx, 10*time.Minute)
	execRes, runErr := runner.Run(rctx, w, nil)
	cancelRun()
	if execRes.SandboxID != "" {
		created = append(created, execRes.SandboxID)
	}
	if runErr != nil || execRes.CleanupErr != nil || execRes.Status != "collected" {
		t.Fatalf("live-ireland [sandbox-run]: status %q cleanup_failed %t: %v", execRes.Status, execRes.CleanupErr != nil, runErr)
	}
	vctx, cancelVerify := context.WithTimeout(ctx, 2*time.Minute)
	m, err := runner.Verify(vctx, w, execRes)
	cancelVerify()
	liCheck(t, "sandbox-run", err)
	offReport, err := evalrun.Run(inputs)
	liCheck(t, "sandbox-offline-compare", err)
	liAssert(t, "sandbox-offline-compare", offReport.Status == evalrun.Pass && offReport.Comparison != nil,
		"offline evaluation did not pass (status %q reason %q)", offReport.Status, offReport.Reason)
	offlineBytes, err := json.Marshal(offReport)
	liCheck(t, "sandbox-offline-compare", err)
	offlineDigest := digest(offlineBytes)
	liAssert(t, "sandbox-offline-compare", offlineDigest == digest(execRes.Artifact) && offlineDigest == m.OutputSHA256,
		"sandbox results digest differs from the offline evaluation")
	liAssert(t, "sandbox-offline-compare", m.Report.Comparison != nil && offReport.Comparison != nil &&
		reflect.DeepEqual(*m.Report.Comparison, *offReport.Comparison),
		"sandbox comparison differs from the offline comparison")
	counts := m.Report.Comparison.Counts
	liAssert(t, "sandbox-run", counts[policy.NewlyEligible] == 98 && counts[policy.Unchanged] == 100 &&
		counts[policy.Unclear] == 2 && counts[policy.LosingEligibility] == 0,
		"counts are %v, want 98 newly eligible, 100 unchanged, 2 unclear, zero losses", liCounts(counts))
	liVerifyIEKey(t, "sandbox-run", m.Report.Comparison)
	providerRecord := liSandboxEvidence(t, "sandbox-run", os.Getenv("SANDCOVERY_API_KEY"), execRes.SandboxID)
	mft.Sandcovery = map[string]any{
		"short_id":         liShortID(execRes.SandboxID),
		"run_id":           runID,
		"results_sha256":   m.OutputSHA256,
		"offline_sha256":   offlineDigest,
		"evaluator_sha256": evaluatorDigest,
		"provider_record":  providerRecord,
	}
	addStage(liStage{
		Name: "sandbox-run", Provenance: "live-sandbox",
		Inputs: pins, Outputs: map[string]string{"results_sha256": m.OutputSHA256, "offline_sha256": offlineDigest},
		Provider: providerRecord, Counts: liCounts(counts),
		Detail: map[string]any{"run_id": runID},
	})

	// Stage 6: recheck the pinned plain text against its bytes. For HTML
	// use the same verified monitor text as production amendment approval.
	archive := documents.Archive(selectedDir)
	for _, source := range ieScheme.Evidence {
		if _, err := archive.Put(source); err != nil {
			liCheck(t, "approval", err)
		}
	}
	activator := &history.Activator{
		History: hist, DB: opsDB, Now: time.Now,
		Inputs: func(context.Context) (history.Pins, error) {
			return history.Pins{
				EvaluatorSHA256: evaluatorDigest, DatasetSHA256: digest(ieScheme.Cases),
				EvaluationDate: ieScheme.EvaluationDate, Mode: "live",
				SchemeSHA256: digest(ieScheme.Manifest),
			}, nil
		},
		VerifyEvidence: func(ctx context.Context, e policy.Evidence) error {
			if ieScheme.Established(e) {
				return liQuoted(archive, e)
			}
			if e != selected.Candidate.Evidence["expansion"] || e.SourceSHA256 != selectedSourceDigest {
				return history.ErrPreview
			}
			if htmlMonitor != nil {
				return liHTMLQuoted(ctx, htmlMonitor, archive, e)
			}
			return liQuoted(archive, e)
		},
	}
	liCheck(t, "approval", activator.ReconcileScheme(ctx, ieScheme.ID))
	reviewer := history.Reviewer{ID: "live-ireland", Human: true, Authenticated: true}
	activeBefore, _ := activator.Active(ctx, ieScheme.ID)
	staleReq := history.ApprovalRequest{
		RunID: runID + "-stale", Branch: cand.Branch,
		BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
	}
	if _, err := activator.Approve(ctx, reviewer, staleReq); err == nil {
		t.Fatal("live-ireland [stale-approval]: stale approval was accepted")
	} else {
		liAssert(t, "stale-approval", errors.Is(err, impact.ErrUnverified),
			"stale approval refused for %v, want ErrUnverified (no matching verified manifest)", err)
	}
	activeAfterStale, _ := activator.Active(ctx, ieScheme.ID)
	liAssert(t, "stale-approval", activeAfterStale == activeBefore, "active pointer moved on a stale approval")

	req := history.ApprovalRequest{
		RunID: runID, Branch: cand.Branch,
		BaseCommit: cand.BaseCommit, CandidateCommit: cand.CandidateCommit,
	}
	approval, err := activator.Approve(ctx, reviewer, req)
	if err != nil {
		// Record the failure honestly before stopping: for a live-HTML
		// candidate this is where a passage that is not a verbatim
		// substring of the raw archived HTML is refused.
		mft.Stages = append(mft.Stages, liStage{
			Name: "approval", Provenance: "live-sandbox",
			Inputs: map[string]string{
				"evaluator_sha256": evaluatorDigest, "dataset_sha256": digest(ieScheme.Cases),
				"scheme_sha256": digest(ieScheme.Manifest), "results_sha256": m.OutputSHA256,
				"source_sha256": selectedSourceDigest,
			},
			Outputs: map[string]string{
				"base_commit": cand.BaseCommit, "candidate_commit": cand.CandidateCommit,
			},
			Detail: map[string]any{
				"run_id": runID, "outcome": "failed", "error": err.Error(), "mode": "live",
				"evaluation_date":              ieScheme.EvaluationDate,
				"stale_approval_refused":       true,
				"active_after_stale_unchanged": true,
				"expansion_passage":            selected.Candidate.Evidence["expansion"].Passage,
			},
		})
		t.Fatalf("live-ireland [approval]: %v", err)
	}
	liAssert(t, "approval", approval.Status == "active", "approval status %q, want active", approval.Status)
	activeAfter, err := activator.Active(ctx, ieScheme.ID)
	liCheck(t, "approval", err)
	liAssert(t, "approval", activeAfter == cand.CandidateCommit, "active pointer is not the candidate")
	addStage(liStage{
		Name: "approval", Provenance: "live-sandbox",
		Inputs: map[string]string{
			"evaluator_sha256": evaluatorDigest, "dataset_sha256": digest(ieScheme.Cases),
			"scheme_sha256": digest(ieScheme.Manifest), "results_sha256": m.OutputSHA256,
		},
		Outputs: map[string]string{
			"base_commit": cand.BaseCommit, "candidate_commit": cand.CandidateCommit,
			"merged_commit": approval.MergedCommit,
		},
		Detail: map[string]any{
			"run_id": runID, "status": approval.Status, "mode": "live",
			"evaluation_date":        ieScheme.EvaluationDate,
			"stale_approval_refused": true, "active_after_stale_unchanged": true,
		},
	})

	// Stage 7: impact apply and case review.
	liCheck(t, "impact-apply", impact.Apply(ctx, opsDB, ieScheme.ID, w))
	summary, err := impact.Summary(ctx, opsDB, runID)
	liCheck(t, "case-review", err)
	holds := 0
	for _, c := range summary.Cases {
		if c.Held {
			holds++
		}
	}
	liAssert(t, "case-review", len(summary.Cases) == 200 && holds == 100,
		"got %d cases and %d holds, want 200 and 100 (98 newly eligible + 2 unclear)", len(summary.Cases), holds)
	liAssert(t, "case-review", summary.Counts[policy.NewlyEligible] == 98 && summary.Counts[policy.Unchanged] == 100 &&
		summary.Counts[policy.Unclear] == 2 && summary.Counts[policy.LosingEligibility] == 0,
		"summary counts are %v", liCounts(summary.Counts))
	explExt, err := impact.Explain(ctx, opsDB, runID, "SYN-IE-008")
	liCheck(t, "case-review", err)
	liAssert(t, "case-review", explExt.Group == policy.NewlyEligible && explExt.Held && explExt.DecisionID != "",
		"SYN-IE-008 is not a held newly eligible case")
	explReg, err := impact.Explain(ctx, opsDB, runID, "SYN-IE-020")
	liCheck(t, "case-review", err)
	liAssert(t, "case-review", explReg.Group == policy.NewlyEligible && explReg.Held && explReg.DecisionID != "",
		"SYN-IE-020 is not a held newly eligible case")

	var caseRows []struct {
		ID           string `json:"id"`
		DOB          string `json:"date_of_birth"`
		UnderSixCard *bool  `json:"under_six_card"`
		OtherRoute   *bool  `json:"other_route"`
	}
	liCheck(t, "case-review", json.Unmarshal(ieScheme.Cases, &caseRows))
	factsFor := func(id string) map[string]any {
		for _, row := range caseRows {
			if row.ID != id {
				continue
			}
			facts := map[string]any{"date_of_birth": row.DOB}
			if row.UnderSixCard != nil {
				facts["under_six_card"] = *row.UnderSixCard
			}
			if row.OtherRoute != nil {
				facts["other_route"] = *row.OtherRoute
			}
			return facts
		}
		return nil
	}
	gExt, okExt := ieScheme.Guidance(factsFor("SYN-IE-008"))
	liAssert(t, "case-review", okExt && gExt.FollowUp == "extended",
		"SYN-IE-008 guidance follow_up is %q (ok %t), want extended", gExt.FollowUp, okExt)
	gReg, okReg := ieScheme.Guidance(factsFor("SYN-IE-020"))
	liAssert(t, "case-review", okReg && gReg.FollowUp == "register",
		"SYN-IE-020 guidance follow_up is %q (ok %t), want register", gReg.FollowUp, okReg)
	extJSON, err := json.Marshal(explExt)
	liCheck(t, "case-review", err)
	regJSON, err := json.Marshal(explReg)
	liCheck(t, "case-review", err)
	mft.Counts = map[string]any{
		"cases":              len(summary.Cases),
		"holds":              holds,
		"newly_eligible":     summary.Counts[policy.NewlyEligible],
		"unchanged":          summary.Counts[policy.Unchanged],
		"unclear":            summary.Counts[policy.Unclear],
		"losing_eligibility": summary.Counts[policy.LosingEligibility],
	}
	addStage(liStage{
		Name: "impact-apply", Provenance: "live-sandbox",
		Inputs: map[string]string{"results_sha256": m.OutputSHA256},
		Outputs: map[string]string{
			"explanation_extended_sha256": digest(extJSON),
			"explanation_register_sha256": digest(regJSON),
		},
		Counts: liCounts(summary.Counts),
		Detail: map[string]any{
			"cases": len(summary.Cases), "holds": holds,
			"extended_case": map[string]any{
				"group": string(explExt.Group), "held": explExt.Held,
				"hold_reason": explExt.HoldReason, "guidance_follow_up": gExt.FollowUp,
			},
			"register_case": map[string]any{
				"group": string(explReg.Group), "held": explReg.Held,
				"hold_reason": explReg.HoldReason, "guidance_follow_up": gReg.FollowUp,
			},
		},
	})

	// Stage 8: reviewed English draft. The en path needs no provider call;
	// the counting transport proves the resolver was never consulted.
	liCheck(t, "reviewed-draft", outreach.Init(ctx, opsDB))
	liCheck(t, "reviewed-draft", impact.ClearHold(ctx, opsDB, runID, "SYN-IE-008", "live-ireland", "synthetic live verification"))
	draftTransport := &liRecordingTransport{}
	tr := outreach.Translator{Templates: ieScheme.Templates, Resolver: discovery.Resolver{Transport: draftTransport}}
	beforeDraft := draftTransport.count()
	draft, err := outreach.Review(ctx, opsDB, tr, runID, "SYN-IE-008", explExt.DecisionID, nil)
	liCheck(t, "reviewed-draft", err)
	draftCalls := draftTransport.count() - beforeDraft
	liAssert(t, "reviewed-draft", draftCalls == 0,
		"English draft creation consulted the discovery provider %d times", draftCalls)
	enTemplate := ieScheme.Templates.Text["en"]
	wantText := strings.Replace(enTemplate, "{{case_id}}", "SYN-IE-008", 1)
	liAssert(t, "reviewed-draft", draft.Language == "en" && draft.Source == "reviewed template" &&
		draft.Text == wantText && strings.Count(draft.Text, "SYN-IE-008") == 1,
		"draft source is %q, language %q, text is not the reviewed template with one substitution", draft.Source, draft.Language)
	approvedDraft, err := outreach.Review(ctx, opsDB, tr, runID, "SYN-IE-008", explExt.DecisionID,
		&outreach.Approval{Digest: draft.Digest, Reviewer: "live-ireland"})
	liCheck(t, "reviewed-draft", err)
	liAssert(t, "reviewed-draft", approvedDraft.ApprovedBy == "live-ireland" && approvedDraft.ApprovedAt != "" &&
		approvedDraft.Digest == draft.Digest && approvedDraft.Text == draft.Text,
		"approved draft differs from the reviewed draft")
	addStage(liStage{
		Name: "reviewed-draft", Provenance: "reviewed-template",
		Inputs: map[string]string{
			"english_template_sha256": digest([]byte(enTemplate)),
		},
		Outputs: map[string]string{
			"draft_sha256":      draft.Digest,
			"draft_text_sha256": digest([]byte(draft.Text)),
		},
		Provider: map[string]any{"source": draft.Source, "language": draft.Language},
		Detail: map[string]any{
			"provider_transport_calls_during_draft": draftCalls,
			"case_id_filled_locally":                true,
			"approved_by":                           approvedDraft.ApprovedBy,
		},
	})

	// Stage 9: the live workspace's own provenance view, then one manual
	// source check whose outcome is recorded honestly either way.
	wsDir := t.TempDir()
	wsHist, err := history.Open(ctx, filepath.Join(wsDir, "policy.doltlite"))
	liCheck(t, "in-product-provenance", err)
	t.Cleanup(func() { wsHist.Close() })
	wsDB, err := store.Open(ctx, filepath.Join(wsDir, "operations.sqlite"))
	liCheck(t, "in-product-provenance", err)
	t.Cleanup(func() { wsDB.Close() })
	api, err := httpapi.Open(ctx, httpapi.Config{
		Schemes: schemes, Scheme: ieScheme,
		DB: wsDB, History: wsHist, Directory: filepath.Join(wsDir, "docs"),
		Tenant: "tenant", Mode: httpapi.ModeLive,
		Live: httpapi.Live{
			OpenCodeAPIKey: os.Getenv("OPENCODE_API_KEY"),
			Sandcovery:     sandcovery.Config{APIKey: os.Getenv("SANDCOVERY_API_KEY")},
			PollEvery:      0,
		},
		Reviewers: map[string]string{"reviewer": password},
		MCPTokens: map[string]string{"reviewer": token},
		Evaluator: evaluator,
	})
	liCheck(t, "in-product-provenance", err)
	t.Cleanup(api.Close)
	srv := httptest.NewServer(api.Handler())
	defer srv.Close()

	doReq := func(stage, method, path string, timeout time.Duration) (int, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, nil)
		liCheck(t, stage, err)
		req.SetBasicAuth("reviewer", password)
		if method == http.MethodPost {
			req.Header.Set("Idempotency-Key", "live-ireland-monitor-check")
		}
		c := srv.Client()
		c.Timeout = timeout
		resp, err := c.Do(req)
		liCheck(t, stage, err)
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		liCheck(t, stage, err)
		return resp.StatusCode, body
	}
	gapPresent := func(v liWorkspaceView, capability string) bool {
		for _, g := range v.Unavailable {
			if g.Capability == capability {
				return true
			}
		}
		return false
	}
	var view liWorkspaceView
	deadline := time.Now().Add(60 * time.Second)
	for {
		status, body := doReq("in-product-provenance", http.MethodGet, "/api/workspace?scheme=ireland", 30*time.Second)
		if status == http.StatusOK {
			liCheck(t, "in-product-provenance", json.Unmarshal(body, &view))
			if !gapPresent(view, "extraction") && !gapPresent(view, "sandbox") {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("live-ireland [in-product-provenance]: workspace still reports gaps %+v", view.Unavailable)
		}
		select {
		case <-time.After(2 * time.Second):
		case <-ctx.Done():
			liCheck(t, "in-product-provenance", ctx.Err())
		}
	}
	liAssert(t, "in-product-provenance", view.Mode == "live" && view.Scheme == "ireland" && view.Jurisdiction == "IE" &&
		view.EvaluationDate == "2023-08-11",
		"workspace view is mode=%q scheme=%q jurisdiction=%q evaluation_date=%q", view.Mode, view.Scheme, view.Jurisdiction, view.EvaluationDate)
	schemeIDs := map[string]bool{}
	for _, s := range view.Schemes {
		schemeIDs[s.ID] = true
	}
	liAssert(t, "in-product-provenance", schemeIDs["pmjay"] && schemeIDs["ireland"],
		"workspace schemes list does not contain both built-in schemes: %+v", view.Schemes)

	monitorStatus, _ := doReq("in-product-monitor-check", http.MethodPost, "/api/monitor?scheme=ireland", 3*time.Minute)
	liAssert(t, "in-product-monitor-check", monitorStatus == http.StatusOK || monitorStatus == http.StatusServiceUnavailable,
		"manual monitor check answered HTTP %d", monitorStatus)
	mStatus, mBody := doReq("in-product-monitor-check", http.MethodGet, "/api/monitor?scheme=ireland", 30*time.Second)
	liAssert(t, "in-product-monitor-check", mStatus == http.StatusOK, "monitor view answered HTTP %d", mStatus)
	var mView liMonitorView
	liCheck(t, "in-product-monitor-check", json.Unmarshal(mBody, &mView))
	liAssert(t, "in-product-monitor-check", mView.LastCheck != nil, "no source check was recorded")
	monitorDetail := map[string]any{
		"post_status": monitorStatus,
		"outcome":     mView.LastCheck.Outcome,
		"listed":      mView.LastCheck.Listed,
		"found":       mView.LastCheck.Found,
		"failed":      mView.LastCheck.Failed,
		"remaining":   mView.LastCheck.Remaining,
		"mode":        mView.Mode,
	}
	addStage(liStage{
		Name: "in-product-provenance", Provenance: "live-workspace",
		Outputs: map[string]string{"workspace_view_sha256": liViewDigest(t, view)},
		Provider: map[string]any{
			"mode": view.Mode, "scheme": view.Scheme, "jurisdiction": view.Jurisdiction,
			"evaluation_date": view.EvaluationDate, "unavailable": view.Unavailable,
			"schemes": view.Schemes,
		},
		Detail: map[string]any{"monitor_check": monitorDetail},
	})

	// Stage 10: cleanup verification.
	var runStatus, cleanupStatus string
	err = opsDB.Reader().QueryRowContext(ctx,
		`SELECT status,cleanup_status FROM runs WHERE id=?`, runID).Scan(&runStatus, &cleanupStatus)
	liCheck(t, "cleanup", err)
	liAssert(t, "cleanup", runStatus == "verified" && cleanupStatus == "destroyed",
		"run is %s/%s", runStatus, cleanupStatus)
	stillRunning := liLiveCount(t, "cleanup", provider)
	liAssert(t, "cleanup", stillRunning == 0, "%d sandboxes still running", stillRunning)
	cleanup := map[string]any{
		"run_id":         runID,
		"status":         runStatus,
		"cleanup_status": cleanupStatus,
		"still_running":  stillRunning,
		"provider":       providerRecord,
	}
	mft.Cleanup = cleanup
	addStage(liStage{
		Name: "cleanup", Provenance: "live-sandbox",
		Outputs: map[string]string{"results_sha256": m.OutputSHA256},
		Detail:  cleanup,
	})

	liCheck(t, "manifest", writeManifest())
	t.Logf("live-ireland complete: counts %v holds %d results %s doh %s",
		liCounts(counts), holds, m.OutputSHA256, doh.Verdict)
}
