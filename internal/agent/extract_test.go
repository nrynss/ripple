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
		Recorded: map[string]Recorded{"c770a690d456a122ffdedf90b7062656c8992f6000ce5570fc37ac5de284f826": {" — Background, paragraph 1, first sentence after the comma", "2024-10-29"}}}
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
				if calls == 0 && q.Instructions != c.Instructions.classify() || calls > 0 && q.Instructions != c.Instructions.generate() && q.Instructions != review || (q.Instructions == review) != (in["draft"] != nil) {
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
			if got.Status != tc.status || (got.Candidate != nil) != tc.draft || calls != len(tc.replies) || strings.Contains(got.Reason, "canary-secret") || got.Status == NeedsReview && got.Reason == "" {
				t.Fatalf("got %+v calls %d", got, calls)
			}
		})
	}
}

// The live evidence in docs/extraction.md was recorded with these exact prompts.
func TestPromptsMatchLiveEvidence(t *testing.T) {
	i := senior(t)
	for prompt, want := range map[string]string{
		i.classify(): "5d063cd904d835658014535d1fe5e0f00eaab050548c4a49b5d18226803189ca",
		i.generate(): "bab70570106d6df65cb19f3da00e3339cf62f83d2466be1f3862277e263ab78b",
		review:       "a011277d21b1382faab9d561b813caa8a0a94441f5bd2a54f56139abf88528ce",
	} {
		if documents.Digest([]byte(prompt)) != want {
			t.Errorf("prompt changed: %s", prompt)
		}
	}
}

// A scheme whose earlier rule this drafting format cannot hold sends nothing.
func TestUnusableInstructions(t *testing.T) {
	c, m, digest, _, _ := fixture(t)
	c.Instructions.Baseline.Expression = policy.Expr{Op: "any", Children: []policy.Expr{c.Instructions.Baseline.Expression}}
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
