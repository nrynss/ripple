package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/policy"
)

func TestCaseOwnershipAndClearance(t *testing.T) {
	dir := t.TempDir()
	a, s, stop := workspace(t, dir)
	var run Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "start", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	base := "/api/runs/" + run.RunID
	request(t, s, "alice", "GET", base+"/events", "", "", 200)
	path := base + "/cases/SYN-003"
	read := func() caseView {
		var d caseView
		if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", path, "", "", 200)), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	check := func(active bool) {
		var view impactView
		raw := request(t, s, "alice", "GET", "/api/impact", "", "", 200)
		if err := json.Unmarshal([]byte(raw), &view); err != nil || view.Active != active || view.RunID != run.RunID || len(view.Cases) != 200 || view.Counts[policy.NewlyEligible] != 50 || view.Counts[policy.Unclear] != 1 || strings.Contains(raw, "evidence") || strings.Contains(raw, "trace") {
			t.Fatal("invalid summary", err)
		}
		request(t, s, "bob", "GET", path, "", "", 404)
		request(t, s, "", "GET", path, "", "", 401)
		if strings.Contains(request(t, s, "bob", "GET", "/api/impact", "", "", 200), "SYN-") {
			t.Fatal("case exposure")
		}
		d := read()
		if d.ID != "SYN-003" || d.Birth == nil || *d.Birth != "1954-10-29" || d.New.Verdict != policy.Eligible || d.NewEvidence["expansion"].Passage == "" || d.Held != active {
			t.Fatalf("boundary case %+v", d)
		}
	}
	check(false)
	clear := func(user, reason string, status int) {
		request(t, s, user, "POST", path+"/clear", "clear", reason, status)
	}
	reason := `{"reason":"Checked the boundary date"}`
	clear("alice", reason, 409)
	c := a.candidate
	approval, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(approval), 200)
	check(true)
	request(t, s, "alice", "GET", base+"/cases/bogus", "", "", 404)
	missing := request(t, s, "alice", "GET", base+"/cases/SYN-005", "", "", 200)
	if !strings.Contains(missing, `"missing":["date_of_birth"]`) || !strings.Contains(missing, `"verdict":"unknown"`) {
		t.Fatal("missing age")
	}
	clear("", reason, 401)
	clear("bob", reason, 404)
	clear("alice", `{"reason":" "}`, 409)
	clear("alice", reason, 200)
	clear("alice", reason, 409)
	stop()
	_, s, stop = workspace(t, dir)
	defer stop()
	if d := read(); d.Held || d.ClearedBy != "alice" || d.ClearanceReason != "Checked the boundary date" {
		t.Fatalf("lost clearance %+v", d)
	}
}
