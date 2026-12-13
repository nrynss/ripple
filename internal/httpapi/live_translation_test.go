package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/outreach"
)

// Only directory discovery and template translation are live. Use the same
// offline source, model and sandbox doubles as TestLiveAmendment so this
// probe never needs credentials or an existing workspace.
func TestLiveTranslation(t *testing.T) {
	if os.Getenv("RIPPLE_LIVE_TRANSLATION") != "1" {
		t.Skip("set RIPPLE_LIVE_TRANSLATION=1 to translate the public PM-JAY template")
	}
	dir := t.TempDir()
	o := &official{text: quote}
	a, s := openExtracting(t, dir, o)
	request(t, s, "alice", "POST", "/api/amendments", "draft", ask, 202)
	if settled(t, s).Status != "reviewed" {
		t.Fatal("fixture amendment failed")
	}
	var run Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "run", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	base := "/api/runs/" + run.RunID
	request(t, s, "alice", "GET", base+"/events", "", "", 200)
	c := a.current()
	b, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(b), 200)
	const id = "SYN-003"
	d, err := impact.Explain(t.Context(), a.db, run.RunID, id)
	if err != nil || !d.Held {
		t.Fatal("expected a held case", err)
	}
	path := base + "/cases/" + id
	body := `{"decision_id":"` + d.DecisionID + `"}`
	request(t, s, "alice", "POST", path+"/outreach", "held", body, 409)
	request(t, s, "alice", "POST", path+"/clear", "clear", `{"reason":"Confirmed synthetic birthday"}`, 200)

	// Observe exactly what crosses the translator boundary. Only the reviewed
	// public input may leave this fixture, even if someone edits a scheme.
	tr := outreach.Live(a.scheme.Templates, nil)
	call := tr.Call
	var translated string
	calls := 0
	tr.Call = func(ctx context.Context, p discovery.Provider, english, lang string) (string, error) {
		calls++
		if calls != 1 || lang != "ml" || documents.Digest([]byte(english)) != "3c8ee95e07867a0578c88044c06402cd3fd628aea0c6de2c9945cfe0cb1723f2" {
			t.Fatal("review the changed translation input before invoking the provider")
		}
		text, err := call(ctx, p, english, lang)
		translated = text
		return text, err
	}
	draft, err := outreach.Review(t.Context(), a.db, tr, run.RunID, id, d.DecisionID, nil)
	if err != nil || calls != 1 || draft.Source != "faceabot-translate/translate_text" || draft.Language != "ml" ||
		strings.Count(translated, "{{case_id}}") != 1 || strings.Contains(translated, id) ||
		draft.Text != strings.ReplaceAll(translated, "{{case_id}}", id) || draft.ApprovedAt != "" {
		t.Fatal("no verified live translation and local substitution", err)
	}
	t.Logf("%s %s en → ml, generic result %q, SHA-256 %s", time.Now().UTC().Format(time.RFC3339), draft.Source, translated, documents.Digest([]byte(translated)))
	// Exercise approval persistence on disposable synthetic data only. This
	// does not attest to linguistic accuracy or contact any recipient.
	approval := func(digest string) string { return `{"decision_id":"` + d.DecisionID + `","digest":"` + digest + `"}` }
	request(t, s, "alice", "POST", path+"/outreach/approve", "stale", approval("stale"), 409)
	approved := request(t, s, "alice", "POST", path+"/outreach/approve", "ok", approval(draft.Digest), 200)
	s.Close()
	a.Close()
	a.db.Close()
	a.history.Close()
	_, s = openExtracting(t, dir, o)
	reopened := request(t, s, "alice", "POST", path+"/outreach", "reopen", body, 200)
	var saved outreach.Draft
	if err := json.Unmarshal([]byte(reopened), &saved); err != nil || approved != reopened || saved.ApprovedBy != "alice" || saved.ApprovedAt == "" || saved.Digest != draft.Digest || saved.Text != draft.Text {
		t.Fatal("approval or local draft changed across restart", err)
	}
	t.Log("held and stale requests refused, synthetic ID filled locally, approved draft identical after restart")
}
