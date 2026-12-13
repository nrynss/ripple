package httpapi

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/outreach"
)

func TestDraftApproval(t *testing.T) {
	dir := t.TempDir()
	a, s, stop := workspace(t, dir)
	var snap Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "start", "", 202)), &snap); err != nil {
		t.Fatal(err)
	}
	run := snap.RunID
	base := "/api/runs/" + run
	request(t, s, "alice", "GET", base+"/events", "", "", 200)
	c := a.current()
	approval, _ := json.Marshal(history.ApprovalRequest{RunID: run, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(approval), 200)
	detail := func(id string) string {
		d, err := impact.Explain(t.Context(), a.db, run, id)
		if err != nil {
			t.Fatal(err)
		}
		return d.DecisionID
	}
	decision := detail("SYN-003")
	path := base + "/cases/SYN-003/outreach"
	body := `{"decision_id":"` + decision + `"}`
	request(t, s, "alice", "POST", path, "held", body, 409)
	clear := func(id string) {
		request(t, s, "alice", "POST", base+"/cases/"+id+"/clear", id, `{"reason":"Confirmed birth date"}`, 200)
	}
	clear("SYN-003")
	request(t, s, "bob", "POST", path, "private", body, 404)
	// A pending draft from an earlier release cannot be approved after
	// the scheme's wording changes. Opening again must regenerate it.
	old := outreach.Replay(outreach.Templates{Language: "ml", Text: map[string]string{
		"en": "Old notice for {{case_id}}.", "ml": "കേസ് {{case_id}}.",
	}})
	prior, err := outreach.Review(t.Context(), a.db, old, run, "SYN-003", decision, nil)
	if err != nil || prior.Text == "" {
		t.Fatal("could not create prior version", err)
	}
	stale := `{"decision_id":"` + decision + `","digest":"` + prior.Digest + `"}`
	request(t, s, "alice", "POST", path+"/approve", "old-version", stale, 409)
	// An edited local translation is also a new version, even with
	// identical English wording. Machine output has no local equivalent.
	old.Templates.Text["en"] = a.scheme.Templates.Text["en"]
	edited, err := outreach.Review(t.Context(), a.db, old, run, "SYN-003", decision, nil)
	if err != nil || edited.Digest == prior.Digest || edited.Text != prior.Text {
		t.Fatal("prior translation unavailable", err)
	}
	request(t, s, "alice", "POST", path+"/approve", "old-translation", strings.Replace(stale, prior.Digest, edited.Digest, 1), 409)
	var draft outreach.Draft
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path, "draft", body, 200)), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Source != "demo/translate" || strings.Count(draft.Text, "SYN-003") != 1 || draft.Language != "ml" ||
		draft.ApprovedAt != "" || draft.Digest == edited.Digest || draft.English != a.scheme.Templates.Text["en"] {
		t.Fatalf("draft %+v", draft)
	}
	// The second locale is exercised exactly: the reviewed Malayalam
	// template with the synthetic case ID filled in locally, once.
	if want := strings.Replace(a.scheme.Templates.Text["ml"], "{{case_id}}", "SYN-003", 1); draft.Text != want {
		t.Fatalf("ml draft text %q, want %q", draft.Text, want)
	}
	request(t, s, "alice", "POST", path+"/approve", "stale-version", stale, 409)
	approve := `{"decision_id":"` + decision + `","digest":"` + draft.Digest + `"}`
	request(t, s, "alice", "POST", path+"/approve", "wrong", strings.ReplaceAll(approve, draft.Digest, "wrong"), 409)
	request(t, s, "alice", "POST", path+"/approve", "wrong-case", strings.ReplaceAll(approve, decision, detail("SYN-007")), 409)
	update := func(verdict string) {
		if _, err := a.db.Writer().Exec("UPDATE decisions SET verdict=? WHERE id=?", verdict, decision); err != nil {
			t.Fatal(err)
		}
	}
	update("ineligible")
	request(t, s, "alice", "POST", path+"/approve", "changed", approve, 409)
	update("eligible")
	if _, err := a.db.Writer().Exec("UPDATE case_impacts SET cleared_at=NULL WHERE decision_id=?", decision); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", path+"/approve", "hold-restored", approve, 409)
	clear("SYN-003")
	request(t, s, "alice", "POST", path+"/approve", "ok", approve, 200)
	request(t, s, "alice", "POST", path+"/approve", "repeat", approve, 409)
	// An approval remains an immutable historical record even if the
	// current wording changes again after approval.
	historyDraft, err := outreach.Review(t.Context(), a.db, old, run, "SYN-003", decision, nil)
	if err != nil || historyDraft.ApprovedBy != "alice" || historyDraft.Digest != draft.Digest || historyDraft.ApprovedAt == "" {
		t.Fatal("approved version changed", err)
	}
	clear("SYN-007")
	tr := outreach.Replay(a.scheme.Templates)
	called := false
	tr.Call = func(_ context.Context, _ discovery.Provider, text, lang string) (string, error) {
		called = true
		if text != a.scheme.Templates.Text["en"] || lang != "ml" {
			t.Fatal("private input")
		}
		return "കേസ്", nil
	}
	id := detail("SYN-007")
	manual, err := outreach.Review(t.Context(), a.db, tr, run, "SYN-007", id, nil)
	if !called || err != nil || manual.Source != discovery.ManualTranslation || manual.Text != "" {
		t.Fatal("missing manual queue", err)
	}
	if _, err = outreach.Review(t.Context(), a.db, tr, run, "SYN-007", id, &outreach.Approval{Digest: manual.Digest, Reviewer: "alice"}); err == nil {
		t.Fatal("manual translation approved")
	}
	stop()
	_, s, stop = workspace(t, dir)
	defer stop()
	var reopened outreach.Draft
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path, "reopen", body, 200)), &reopened); err != nil || reopened != historyDraft {
		t.Fatal("approval history unavailable", err)
	}
}
