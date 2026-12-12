package httpapi

import (
	"encoding/json"
	"testing"

	"github.com/nrynss/ripple/internal/history"
)

func TestApprovalBoundToLatestOwnedRun(t *testing.T) {
	dir := t.TempDir()
	a, s, closeFirst := workspace(t, dir)
	var state reviewState
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/review", "", "", 200)), &state); err != nil || state.Status != "pending" {
		t.Fatalf("initial review %v %q", err, state.Status)
	}
	start := func(key string) string {
		var run Snapshot
		if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", key, "", 202)), &run); err != nil {
			t.Fatal(err)
		}
		request(t, s, "alice", "GET", "/api/runs/"+run.RunID+"/events", "", "", 200)
		return run.RunID
	}
	c := state.Candidate
	req := history.ApprovalRequest{RunID: start("one"), Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit}
	approve := func(user string, status int) {
		b, _ := json.Marshal(req)
		request(t, s, user, "POST", "/api/approve", "accept", string(b), status)
	}
	latest := start("two")
	approve("alice", 409)
	req.RunID = latest
	approve("bob", 409)
	approve("", 401)
	req.CandidateCommit = "changed"
	approve("alice", 409)
	req.CandidateCommit = c.CandidateCommit
	approve("alice", 200)
	approve("alice", 409)
	if got, err := a.amendment.Load().activator.Active(t.Context(), c.Scheme); err != nil || got != c.CandidateCommit {
		t.Fatal("missing activation", err)
	}
	closeFirst()
	_, s, closeSecond := workspace(t, dir)
	defer closeSecond()
	approve("alice", 409)
	if err := json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/review", "", "", 200)), &state); err != nil || state.Status != "active" {
		t.Fatal("missing approval", err)
	}
}
