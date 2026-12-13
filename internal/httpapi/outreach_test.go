package httpapi

import (
	"context"
	"encoding/json"
	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/outreach"
	"strings"
	"testing"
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
	var draft outreach.Draft
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path, "draft", body, 200)), &draft); err != nil {
		t.Fatal(err)
	}
	if draft.Source != "demo/translate" || !strings.Contains(draft.Text, "SYN-003") || draft.Language != "ml" || draft.ApprovedAt != "" {
		t.Fatalf("draft %+v", draft)
	}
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
	request(t, s, "alice", "POST", path+"/approve", "ok", approve, 200)
	request(t, s, "alice", "POST", path+"/approve", "repeat", approve, 409)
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
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path, "reopen", body, 200)), &draft); err != nil || draft.ApprovedBy != "alice" || draft.ApprovedAt == "" {
		t.Fatal("approval history unavailable", err)
	}
}
