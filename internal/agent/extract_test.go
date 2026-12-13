package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/store"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// senior mirrors the PM-JAY instructions, which import this package.
func senior(t *testing.T) Instructions {
	t.Helper()
	raw, err := os.ReadFile("../../testdata/rules/old-policy.json")
	if err != nil {
		t.Fatal(err)
	}
	old, err := policy.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return Instructions{Programme: "AB PM-JAY", Topic: "expanding AB PM-JAY health coverage to senior citizens", Fields: old.Fields, Baseline: old,
		Recorded: map[string]Recorded{"c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826": {Location: " — Background, paragraph 1, first sentence after the comma", Date: "2024-10-29"}}}
}

func fixture(t *testing.T) (Client, *monitor.Monitor, string, string, *sqlite.DB) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(t.Context(), filepath.Join(dir, "operations.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	read := func(path string) []byte {
		b, err := os.ReadFile("../../testdata/" + path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	excerpt := read("policy/pib-2069177.txt")
	candidate := read("rules/new-policy.json")
	clock := func() time.Time { return time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC) }
	m, err := monitor.New(t.Context(), monitor.Config{DB: db, Directory: dir, Replay: true, Transport: monitor.PMJAYReplay(excerpt, clock), Clock: clock})
	if err != nil {
		t.Fatal(err)
	}
	docs, err := m.Refresh(t.Context())
	if err != nil || len(docs) != 1 {
		t.Fatalf("replay: %v", err)
	}
	return Client{Instructions: senior(t), APIKey: "replay", Archive: documents.Archive(dir), Transport: Replay(senior(t), candidate)}, m, docs[0].SHA256, string(candidate), db
}

func TestReplay(t *testing.T) {
	c, m, digest, _, _ := fixture(t)
	r := c.Extract(t.Context(), m, digest, "")
	if r.Status != Reviewed || r.Candidate == nil || r.Candidate.Evidence["expansion"].SourceSHA256 != digest {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(string(c.Archive), digest), []byte("corrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	c.Transport = transport(func(*http.Request) (*http.Response, error) { t.Fatal("sent corrupt archive"); return nil, nil })
	if got := c.Extract(t.Context(), m, digest, ""); got.Status != NeedsReview || got.Stage != "source" {
		t.Fatal(got)
	}
}

func TestExtraction(t *testing.T) {
	c, m, digest, valid, _ := fixture(t)
	c.LiveUseVerified = true
	seen := map[string]bool{}
	c.APIKey = "canary-secret"
	replace := func(from, to string) string { return strings.Replace(valid, from, to, 1) }
	for _, tc := range []struct {
		name, status string
		draft        bool
		replies      []string
	}{
		{"success", Reviewed, true, []string{"RELEVANT", valid, "VERIFIED"}},
		{"irrelevant", Irrelevant, false, []string{"IRRELEVANT"}},
		{"review rejection", NeedsReview, true, []string{"RELEVANT", valid, "REJECT"}},
		{"scoped success", Reviewed, true, []string{"RELEVANT", valid, "VERIFIED"}},
		{"scoped rejection", NeedsReview, true, []string{"RELEVANT", valid, "REJECT DATE"}},
		{"scoped unsolicited detail", NeedsReview, true, []string{"RELEVANT", valid, "REJECT DATE canary-secret"}},
		{"scoped ambiguous", NeedsReview, true, []string{"RELEVANT", valid, "VERIFIED\nREJECT"}},
		{"review refusal", NeedsReview, true, []string{"RELEVANT", valid, "refusal"}},
		{"review quota", NeedsReview, true, []string{"RELEVANT", valid, "quota"}},
		{"bad classification", NeedsReview, false, []string{"probably"}},
		{"bad policy", NeedsReview, false, []string{"RELEVANT", "{}", "{"}},
		{"untrusted source", NeedsReview, false, []string{"RELEVANT", replace(digest, strings.Repeat("0", 64)), replace("Minister", "President")}},
		{"bad baseline", NeedsReview, false, []string{"RELEVANT", replace("simplified", "certain"), replace("simplified", "certain")}},
		{"unsupported threshold", NeedsReview, false, []string{"RELEVANT", replace(`"value": 70`, `"value": 71`), replace(`"value": true`, `"value": false`)}},
		{"unknown operation", NeedsReview, false, []string{"RELEVANT", replace("gte", "script"), replace("gte", "script")}},
		{"one repair", Reviewed, true, []string{"RELEVANT", "{}", valid, "VERIFIED"}},
		{"refusal", NeedsReview, false, []string{"RELEVANT", "refusal"}},
		{"quota", NeedsReview, false, []string{"quota"}},
		{"malformed", NeedsReview, false, []string{"malformed"}},
		{"redirect", NeedsReview, false, []string{"redirect"}},
		{"oversized", NeedsReview, false, []string{"oversized"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := c
			if strings.HasPrefix(tc.name, "scoped ") {
				c.Instructions.Scope = "Synthetic population already resident in this jurisdiction."
			}
			var session string
			calls := 0
			c.Transport = transport(func(r *http.Request) (*http.Response, error) {
				defer r.Body.Close()
				id := r.Header.Get("x-opencode-session")
				if calls == 0 {
					if !strings.HasPrefix(id, "ses_") || len(id) < 24 || seen[id] {
						t.Fatal("missing or reused extraction session")
					}
					session, seen[id] = id, true
				}
				if id != session || r.UserAgent() != "Ripple-Policy-Extractor/1.0" {
					t.Fatal("unstable session or incorrect client identity")
				}
				if calls >= len(tc.replies) {
					t.Fatalf("unexpected call %d", calls+1)
				}
				if r.Method != "POST" || r.URL.String() != "https://opencode.ai/inference/go/openai/v1/responses" || r.Header.Get("Authorization") != "Bearer canary-secret" {
					t.Fatal("unexpected endpoint or key")
				}
				b, err := io.ReadAll(r.Body)
				var q request
				if err != nil || json.Unmarshal(b, &q) != nil || q.Model != "subq-savant-1.4-free" || q.Store || q.MaxOutputTokens != maxOutput {
					t.Fatal("invalid request")
				}
				for _, forbidden := range []string{"canary-secret", "SYN-", "household", "case_id", "decision", "1954-10", "previous_response_id"} {
					if bytes.Contains(b, []byte(forbidden)) {
						t.Fatalf("private input %s", forbidden)
					}
				}
				var in map[string]json.RawMessage
				if json.Unmarshal([]byte(q.Input), &in) != nil || !strings.Contains(q.Input, digest) {
					t.Fatal("missing evidence")
				}
				for k := range in {
					switch k {
					case "text", "source_sha256", "location", "demonstration_date", "confirmed_date", "fields", "baseline", "repair", "draft":
					default:
						t.Fatalf("unexpected input %q", k)
					}
				}
				if calls == 0 && q.Instructions != c.Instructions.classify() || calls > 0 && q.Instructions != c.Instructions.generate() && q.Instructions != c.Instructions.review() || (q.Instructions == c.Instructions.review()) != (in["draft"] != nil) {
					t.Fatal("invalid stage")
				}
				reply := tc.replies[calls]
				calls++
				status := 200
				header := http.Header{}
				switch reply {
				case "quota":
					status = 429
					reply = "canary-secret"
				case "redirect":
					status = 307
					header.Set("Location", "https://example.invalid/")
				case "malformed":
					reply = "{"
				case "oversized":
					reply = strings.Repeat("x", maxReply+1)
				case "refusal":
					reply = `{"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"canary-secret"}]}]}`
				default:
					s, _ := json.Marshal(reply)
					reply = `{"status":"completed","output":[{"type":"reasoning"},{"type":"message","role":"assistant","content":[{"type":"output_text","text":` + string(s) + `}]}]}`
				}
				return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(reply))}, nil
			})
			got := c.Extract(t.Context(), m, digest, "")
			if tc.name == "scoped rejection" && got.Reason != "independent review did not verify draft (effective date)" {
				t.Fatalf("lost bounded reason: %q", got.Reason)
			}
			if got.Status != tc.status || (got.Candidate != nil) != tc.draft || calls != len(tc.replies) || strings.Contains(got.Reason, "canary-secret") || got.Status == NeedsReview && got.Reason == "" {
				t.Fatalf("got %+v calls %d", got, calls)
			}
		})
	}
}

func TestScopedReview(t *testing.T) {
	i := senior(t)
	i.Scope = "Eligibility only."
	earlier, err := json.Marshal(i.Baseline.Expression)
	if err != nil {
		t.Fatal(err)
	}
	for _, prompt := range []string{i.generate(), i.review()} {
		if !strings.Contains(prompt, i.Scope) || !strings.Contains(prompt, string(earlier)) || !strings.Contains(prompt, safety) {
			t.Fatal("missing trusted scope, original expression or safety instruction")
		}
	}
	const refusal = "independent review did not verify draft"
	for verdict, suffix := range map[string]string{
		"REJECT RELEVANCE": " (relevance)", "REJECT CITATION": " (citation)",
		"REJECT DATE": " (effective date)", "REJECT THRESHOLD": " (threshold)",
		"REJECT EXCEPTION": " (exception)", "REJECT BASELINE": " (prior coverage)",
		"REJECT OTHER": "", "REJECT": "", "REJECT DATE\ncanary-secret": "",
		"REJECT unexpected": "", "REJECT BASELINE " + strings.Repeat("x", 4096): "",
	} {
		if got := reviewReason(verdict); got != refusal+suffix {
			t.Errorf("unexpected diagnostic %q", got)
		}
	}
}

// The live evidence in docs/extraction.md was recorded with these exact prompts.
func TestPromptsMatchLiveEvidence(t *testing.T) {
	i := senior(t)
	for prompt, want := range map[string]string{
		i.classify(): "5d063cd904d835658014535d1fe5e0f00eaab050548c4a49b5d18226803189ca",
		i.generate(): "bab70570106d6df65cb19f3da00e3339cf62f83d2466be1f3862277e263ab78b",
		i.review():   "a011277d21b1382faab9d561b813caa8a0a94441f5bd2a54f56139abf88528ce",
	} {
		if documents.Digest([]byte(prompt)) != want {
			t.Errorf("prompt changed: %s", prompt)
		}
	}
}

// A scheme whose earlier rule this drafting format cannot hold sends nothing:
// a baseline carrying an expansion predicate is not baseline-only.
func TestUnusableInstructions(t *testing.T) {
	c, m, digest, _, _ := fixture(t)
	c.Instructions.Baseline.Expression = policy.Expr{Op: "any", Children: []policy.Expr{c.Instructions.Baseline.Expression, {Op: "lt", Field: "age_on_date", Value: json.Number("8"), ClauseID: "expansion"}}}
	c.Transport = transport(func(*http.Request) (*http.Response, error) { t.Fatal("sent a prompt"); return nil, nil })
	if got := c.Extract(t.Context(), m, digest, ""); got.Status != NeedsReview || got.Stage != "source" {
		t.Fatal(got)
	}
}

func TestUnverifiedLiveUse(t *testing.T) {
	c, m, digest, _, _ := fixture(t)
	c.APIKey = "canary-secret"
	c.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("attempted unverified provider use")
		return nil, nil
	})
	if got := c.Extract(t.Context(), m, digest, ""); got.Status != NeedsReview || got.Stage != "classification" || !strings.Contains(got.Reason, "unverified") {
		t.Fatal(got)
	}
}

func TestTamperedPassageAndDigest(t *testing.T) {
	c, m, digest, _, db := fixture(t)
	tx, err := db.BeginWrite(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	const forged = "unrelated private information"
	if _, err := tx.ExecContext(t.Context(), "UPDATE monitored_documents SET passage=?, text_sha256=? WHERE sha256=?", forged, documents.Digest([]byte(forged)), digest); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	c.LiveUseVerified = true
	c.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("sent text unrelated to archive")
		return nil, nil
	})
	if got := c.Extract(t.Context(), m, digest, ""); got.Status != NeedsReview || got.Stage != "source" {
		t.Fatal(got)
	}
}

func TestConditional(t *testing.T) {
	const quote = "all senior citizens aged 70 years and above"
	for text, want := range map[string]bool{
		"The PM launched cover for " + quote + ". This helps all senior citizens regardless of income.":                 false,
		"Unless it rains, trains run. Officials spoke. The PM launched cover for " + quote + ". It helps. If so, good.": false,
		quote: false,
		"Cover for " + quote + ", with the exception of those in another scheme.":               true,
		"Cover for " + quote + ", provided they are not in another scheme.":                     true,
		"Cover for " + quote + " if they are not covered.":                                      true,
		"Cover for " + quote + " whose income is below 3 lakh.":                                 true,
		"Cover for " + quote + ", said Dr. Rao, except those in another scheme.":                true,
		"Cover for " + quote + ". Those in another scheme are excluded.":                        true,
		"Cover for " + quote + ". The scheme was not implemented in two states.":                true,
		"Cover for " + quote + ". It helps. Later, cover for " + quote + " unless they refuse.": true,
	} {
		if conditional(text, quote) != want {
			t.Errorf("want %v: %s", want, text)
		}
	}
}

func TestExclusion(t *testing.T) {
	for text, want := range map[string]bool{
		"informed that the scheme was not implemented in Delhi and West Bengal": true,
		"It is not being implemented there":                                     true,
		"It has not yet been rolled out there":                                  true,
		"All states, with the exception of two":                                 true,
		"Cover for all senior citizens aged 70 years":                           false,
	} {
		if exclusion.MatchString(text) != want {
			t.Errorf("want %v: %s", want, text)
		}
	}
}

func TestStatedDate(t *testing.T) {
	if states("From 29 October 2024", "2024-10-09") || states("ref 12024-10-29", "2024-10-29") {
		t.Fatal("matched part of another date")
	}
	if !states("From 29 October 2024, all", "2024-10-29") || !states("(2024-10-29)", "2024-10-29") {
		t.Fatal("missed a stated date")
	}
}

func TestLongReleaseIsQuick(t *testing.T) {
	start := time.Now()
	conditional(strings.Repeat("Go. A ", 22000)+"aged 70", "aged 70")
	if took := time.Since(start); took > 5*time.Second {
		t.Fatal("condition check took", took)
	}
}

func compositeBaseline() (policy.Expr, policy.Expr, policy.Expr) {
	underSix := policy.Expr{Op: "lt", Field: "age_on_date", Value: json.Number("6"), ClauseID: "baseline"}
	other := policy.Expr{Op: "eq", Field: "other_route", Value: true, ClauseID: "baseline"}
	return policy.Expr{Op: "any", Children: []policy.Expr{underSix, other}}, underSix, other
}

func TestUsableCompositeBaseline(t *testing.T) {
	fields := map[string]string{"date_of_birth": "date", "other_route": "boolean", "under_six_card": "boolean"}
	composite, underSix, other := compositeBaseline()
	base := policy.Policy{Version: "baseline", Fields: fields, Evidence: map[string]policy.Evidence{"baseline": {Passage: "p", SourceSHA256: strings.Repeat("a", 64), Location: "l"}}, Expression: composite}
	usableWith := func(e policy.Expr) bool {
		b := base
		b.Expression = e
		return Instructions{Programme: "X", Topic: "Y", Fields: fields, Baseline: b}.usable()
	}
	expansion := policy.Expr{Op: "lt", Field: "age_on_date", Value: json.Number("8"), ClauseID: "expansion"}
	for name, e := range map[string]policy.Expr{
		"composite":       composite,
		"nested":          {Op: "any", Children: []policy.Expr{{Op: "any", Children: []policy.Expr{underSix}}, other}},
		"not":             {Op: "not", Children: []policy.Expr{underSix}},
		"single baseline": underSix,
	} {
		if !usableWith(e) {
			t.Errorf("%s composite baseline not usable", name)
		}
	}
	for name, e := range map[string]policy.Expr{
		"stray expansion leaf": {Op: "any", Children: []policy.Expr{underSix, expansion}},
		"empty logical":        {Op: "any"},
		"expansion leaf":       expansion,
		"unknown-op leaf":      {Op: "script", Field: "age_on_date", ClauseID: "baseline"},
		"nested unknown-op":    {Op: "any", Children: []policy.Expr{underSix, {Op: "bogus", Field: "age_on_date", ClauseID: "baseline"}}},
	} {
		if usableWith(e) {
			t.Errorf("%s baseline usable", name)
		}
	}
	// The PM-JAY single-leaf baseline stays usable, exactly as before.
	if !senior(t).usable() {
		t.Fatal("PM-JAY leaf baseline not usable")
	}
}

func TestCitedCompositeBaseline(t *testing.T) {
	earlier, underSix, _ := compositeBaseline()
	expansion := policy.Expr{Op: "lt", Field: "age_on_date", Value: json.Number("8"), ClauseID: "expansion"}
	amended := policy.Expr{Op: "any", Children: []policy.Expr{earlier, expansion}}
	const passage = "children aged under 8 in Ireland"
	if !cited(amended, earlier, passage) {
		t.Fatal("verbatim composite baseline not cited")
	}
	if !cited(earlier, earlier, "") {
		t.Fatal("baseline copied at the root not cited")
	}
	stray := policy.Expr{Op: "any", Children: []policy.Expr{underSix, expansion}}
	if cited(stray, earlier, passage) {
		t.Fatal("stray baseline leaf cited as the whole earlier rule")
	}
	alteredLeaf := policy.Expr{Op: "lt", Field: "age_on_date", Value: json.Number("7"), ClauseID: "baseline"}
	altered := policy.Expr{Op: "any", Children: []policy.Expr{{Op: "any", Children: []policy.Expr{alteredLeaf, earlier.Children[1]}}, expansion}}
	if cited(altered, earlier, passage) {
		t.Fatal("altered baseline subtree cited")
	}
	// PM-JAY leaf behaviour is unchanged.
	pmEarlier := senior(t).Baseline.Expression
	pmExpansion := policy.Expr{Op: "gte", Field: "age_on_date", Value: json.Number("70"), ClauseID: "expansion"}
	pmAmended := policy.Expr{Op: "any", Children: []policy.Expr{pmEarlier, pmExpansion}}
	if !cited(pmAmended, pmEarlier, "aged 70 years and above") {
		t.Fatal("PM-JAY leaf baseline not cited")
	}
	pmStray := policy.Expr{Op: "any", Children: []policy.Expr{{Op: "eq", Field: "previously_eligible", Value: false, ClauseID: "baseline"}, pmExpansion}}
	if cited(pmStray, pmEarlier, "aged 70 years and above") {
		t.Fatal("altered PM-JAY baseline leaf cited")
	}
}

func TestReviewedExclusion(t *testing.T) {
	c, m, digest, raw, _ := fixture(t)
	candidate, err := policy.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	const (
		opening = "Today, the Prime Minister launched expansion of health coverage to all senior citizens aged 70 years and above. It helps many families. "
		count   = "This count excludes children who hold a medical card."
		reason  = "the release mentions an exclusion that a rule cannot hold"
	)
	fixed := c.Instructions.Recorded[digest]
	fixed.ReviewedExclusion = count
	c.Instructions.Recorded[digest] = fixed
	in, ok := c.source(t.Context(), m, digest)
	if !ok || in.reviewedExclusion != count {
		t.Fatal("missing reviewed sentence")
	}
	for _, tc := range []struct{ name, text, want string }{
		{"reviewed count", count, ""},
		{"negation", "Children who do not hold a medical card are ineligible.", reason},
		{"added exclusion", "This count excludes children who hold a medical card and excludes children aged seven.", reason},
		{"added group", "This count excludes children who hold a medical card and children aged seven.", reason},
		{"second occurrence", count + " " + count, reason},
		{"digit after count", count + " 90% of children are ineligible.", reason},
		{"lowercase after count", count + " many children are ineligible.", reason},
		{"exclusion before count", "Some children are exempt. " + count, reason},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := in
			input.Text = opening + tc.text
			if got := input.check(candidate); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	delete(c.Instructions.Recorded, digest)
	c.Instructions.Recorded[strings.Repeat("0", 64)] = fixed
	unknown, ok := c.source(t.Context(), m, digest)
	if !ok {
		t.Fatal("missing source")
	}
	unknown.Text = opening + count
	candidateEvidence := candidate.Evidence["expansion"]
	candidateEvidence.Location = unknown.Location
	candidate.Evidence["expansion"] = candidateEvidence
	if got := unknown.check(candidate); got != reason {
		t.Fatalf("unreviewed source got %q, want %q", got, reason)
	}
}
