package httpapi

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
)

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}
func TestAssistant(t *testing.T) {
	a, s, stop := workspace(t, t.TempDir())
	defer stop()
	alice := strings.Repeat("a", 32)
	bob := strings.Repeat("b", 32)
	for _, bad := range []map[string]string{{"unknown": alice}, {"alice": "weak"}, {"alice": alice, "bob": alice}} {
		if a.configureMCP(bad) == nil {
			t.Fatal("invalid token binding")
		}
	}
	if err := a.configureMCP(map[string]string{"alice": alice, "bob": bob}); err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", "/mcp", "", "{}", 401)
	connect := func(secret string) *sdk.ClientSession {
		client := sdk.NewClient(&sdk.Implementation{Name: "ripple-test", Version: "1"}, nil)
		sess, err := client.Connect(t.Context(), &sdk.StreamableClientTransport{Endpoint: s.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(secret), Timeout: 5 * time.Second}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return sess
	}
	owner, other := connect(alice), connect(bob)
	defer owner.Close()
	defer other.Close()
	tools, err := owner.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if strings.Join(names, ",") != "check_for_updates,draft_outreach,explain_case,get_amendment_diff,get_impact_preview,get_policy_history,list_monitored_schemes,list_pending_amendments,list_stale_decisions" {
		t.Fatal(names)
	}
	call := func(session *sdk.ClientSession, name string, args map[string]string, ok bool) string {
		t.Helper()
		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := result.Content[0].(*sdk.TextContent).Text
		if result.IsError == ok {
			t.Fatalf("%s expected success=%v got %.120s", name, ok, text)
		}
		if ok && !strings.HasPrefix(text, `{"mode":"replay",`) {
			t.Fatalf("%s lacks provenance: %.120s", name, text)
		}
		return text
	}
	empty := map[string]string{}
	for _, name := range []string{"list_monitored_schemes", "check_for_updates", "list_pending_amendments", "get_amendment_diff", "get_policy_history"} {
		call(owner, name, empty, true)
	}
	call(owner, "check_for_updates", empty, false)
	call(other, "check_for_updates", empty, true)
	var run Snapshot
	if err = json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "preview", "", 202)), &run); err != nil {
		t.Fatal(err)
	}
	path := "/api/runs/" + run.RunID
	request(t, s, "alice", "GET", path+"/events", "", "", 200)
	var ui, assistant impactView
	if err = json.Unmarshal([]byte(request(t, s, "alice", "GET", "/api/impact", "", "", 200)), &ui); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal([]byte(call(owner, "get_impact_preview", empty, true)), &struct{ Result *impactView }{&assistant}); err != nil || ui.RunID != run.RunID || assistant.RunID != ui.RunID || !maps.Equal(ui.Counts, assistant.Counts) {
		t.Fatal("manifest mismatch", err)
	}
	input := map[string]string{"run_id": run.RunID, "case_id": "SYN-003"}
	call(other, "get_impact_preview", empty, false)
	call(other, "explain_case", input, false)
	if strings.Contains(call(owner, "explain_case", input, true), "1954-10-29") {
		t.Fatal("birth date exposed")
	}
	c := a.candidate
	approval, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(approval), 200)
	held := call(owner, "list_stale_decisions", empty, true)
	if !strings.Contains(held, "SYN-003") {
		t.Fatal("missing hold")
	}
	call(other, "list_stale_decisions", empty, false)
	request(t, s, "alice", "POST", path+"/cases/SYN-003/clear", "clear", `{"reason":"confirmed birthday"}`, 200)
	detail, err := impact.Explain(t.Context(), a.db, run.RunID, "SYN-003")
	if err != nil {
		t.Fatal(err)
	}
	input["decision_id"] = detail.DecisionID
	call(other, "draft_outreach", input, false)
	if !strings.Contains(call(owner, "draft_outreach", input, true), "SYN-003") {
		t.Fatal("draft missing")
	}
	call(owner, "draft_outreach", input, false)
}
