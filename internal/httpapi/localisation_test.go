package httpapi

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nrynss/ripple/internal/discovery"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/mcp"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/scheme"
)

// T9.7 (#69): the case detail carries the scheme's reviewer guidance in
// Ireland, and none in PM-JAY. The Irish draft flow then exercises the
// held, stale-decision and approval gates against the English template.
func TestIrelandGuidanceAndOutreach(t *testing.T) {
	a, s, stop := multiWorkspace(t, t.TempDir())
	defer stop()

	// PM-JAY supplies no guidance: the key is absent, not empty.
	pmjayRun := startRun(t, s, "pmjay-guidance")
	awaitRun(t, s, pmjayRun.RunID)
	raw := request(t, s, "alice", "GET", "/api/runs/"+pmjayRun.RunID+"/cases/SYN-003", "", "", 200)
	var pmjayView caseView
	if err := json.Unmarshal([]byte(raw), &pmjayView); err != nil || pmjayView.Guidance != nil || strings.Contains(raw, `"guidance"`) {
		t.Fatalf("pmjay detail gained guidance: %s", raw)
	}

	switchTo(t, s, scheme.Ireland, 200)
	run := startRun(t, s, "ie-guidance")
	awaitRun(t, s, run.RunID)
	base := "/api/runs/" + run.RunID

	const hseLink = "https://www2.hse.ie/services/schemes-allowances/gp-visit-cards/under-8s/"
	for _, tc := range []struct {
		id       string
		followUp string
		contains []string
	}{
		{"SYN-IE-008", "extended", []string{"extended automatically", "does not need to register", "1 July 2023"}},
		{"SYN-IE-017", "extended", []string{"extended automatically", "does not need to register"}},
		{"SYN-IE-007", "register", []string{"needs to be registered for an under-8s GP visit card"}},
		{"SYN-IE-020", "register", []string{"turned 6 before 1 July 2023", "needs to be registered"}},
		{"SYN-IE-025", "register", []string{"needs to be registered"}},
		{"SYN-IE-005", "none", []string{"already has an under-six GP visit card", "does not need to register again"}},
		{"SYN-IE-028", "none", []string{"11 August 2023", "does not apply"}},
		{"SYN-IE-003", "none", []string{"already covered another way"}},
		{"SYN-IE-034", "unclear", []string{"missing or cannot be read", "confirm the facts"}},
	} {
		raw := request(t, s, "alice", "GET", base+"/cases/"+tc.id, "", "", 200)
		var view caseView
		if err := json.Unmarshal([]byte(raw), &view); err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
		if view.Guidance == nil || view.Guidance.FollowUp != tc.followUp {
			t.Fatalf("%s guidance %+v, want follow_up %q", tc.id, view.Guidance, tc.followUp)
		}
		for _, want := range tc.contains {
			if !strings.Contains(view.Guidance.Body, want) {
				t.Errorf("%s guidance body %q lacks %q", tc.id, view.Guidance.Body, want)
			}
		}
		if tc.followUp == "register" || tc.followUp == "extended" {
			if view.Guidance.Link != hseLink || !strings.HasPrefix(view.Guidance.LinkLabel, "HSE: GP visit cards for children under 8") {
				t.Errorf("%s guidance link %q/%q", tc.id, view.Guidance.Link, view.Guidance.LinkLabel)
			}
		} else if view.Guidance.Link != "" {
			t.Errorf("%s %s guidance unexpectedly links %q", tc.id, tc.followUp, view.Guidance.Link)
		}
		if tc.followUp == "extended" {
			for _, forbidden := range []string{"needs to be registered", "must register", "needs to register"} {
				if strings.Contains(view.Guidance.Body, forbidden) {
					t.Errorf("%s extended guidance instructs registration: %q", tc.id, view.Guidance.Body)
				}
			}
		}
	}

	// Assistants get the same reviewer context through explain_case.
	tools := a.tools(Reviewer{Tenant: "tenant", ID: "alice"})
	explained, err := tools.Explain(t.Context(), mcp.Case{RunID: run.RunID, CaseID: "SYN-IE-008"})
	if err != nil {
		t.Fatal(err)
	}
	result, ok := explained.(map[string]any)
	guidance, isGuidance := result["guidance"].(*scheme.Guidance)
	if !ok || !isGuidance || guidance == nil || guidance.FollowUp != "extended" {
		t.Fatalf("explain_case guidance %+v", explained)
	}

	// Approve the amendment, then exercise the draft gates for an extended
	// (no-registration) family.
	c := reviewOf(t, s, "/api/review").Candidate
	approval, _ := json.Marshal(history.ApprovalRequest{RunID: run.RunID, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "ie-approve", string(approval), 200)
	decision := func(id string) string {
		d, err := impact.Explain(t.Context(), a.db, run.RunID, id)
		if err != nil {
			t.Fatal(err)
		}
		return d.DecisionID
	}
	extended := decision("SYN-IE-008")
	path := base + "/cases/SYN-IE-008/outreach"
	body := `{"decision_id":"` + extended + `"}`
	// Hold enforcement: a held newly eligible case cannot be drafted.
	request(t, s, "alice", "POST", path, "ie-held", body, 409)
	request(t, s, "alice", "POST", base+"/cases/SYN-IE-008/clear", "ie-clear", `{"reason":"Confirmed synthetic card record"}`, 200)
	// Stale decision: another case's decision cannot draft this one.
	stale := `{"decision_id":"` + decision("SYN-IE-007") + `"}`
	request(t, s, "alice", "POST", path, "ie-stale", stale, 409)

	template := ireland(t).Templates.Text["en"]
	var draft outreach.Draft
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path, "ie-draft", body, 200)), &draft); err != nil {
		t.Fatal(err)
	}
	wantText := strings.Replace(template, "{{case_id}}", "SYN-IE-008", 1)
	if draft.Source != "reviewed template" || draft.Language != "en" || draft.Text != wantText ||
		draft.English != template || strings.Count(draft.Text, "SYN-IE-008") != 1 || draft.ApprovedAt != "" {
		t.Fatalf("ie draft %+v, want text %q", draft, wantText)
	}
	approveBody := `{"decision_id":"` + extended + `","digest":"` + draft.Digest + `"}`
	var approved outreach.Draft
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", path+"/approve", "ie-ok", approveBody, 200)), &approved); err != nil {
		t.Fatal(err)
	}
	if approved.Digest != draft.Digest || approved.Text != draft.Text || approved.ApprovedBy != "alice" || approved.ApprovedAt == "" {
		t.Fatalf("approved draft changed beyond approval: %+v", approved)
	}
	request(t, s, "alice", "POST", path+"/approve", "ie-repeat", approveBody, 409)
}

// A scheme whose templates cannot be checked (here an unsupported language,
// standing in for a damaged or missing locale) queues a labelled manual
// translation. The reviewer sees the queue state and can never approve it.
func TestManualQueueRefusesApprovalWhenTemplatesInvalid(t *testing.T) {
	dir := t.TempDir()
	a, s, stop := workspace(t, dir)
	defer stop()
	var snap Snapshot
	if err := json.Unmarshal([]byte(request(t, s, "alice", "POST", "/api/runs", "start", "", 202)), &snap); err != nil {
		t.Fatal(err)
	}
	run := snap.RunID
	request(t, s, "alice", "GET", "/api/runs/"+run+"/events", "", "", 200)
	c := a.current()
	approval, _ := json.Marshal(history.ApprovalRequest{RunID: run, Branch: c.Branch, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit})
	request(t, s, "alice", "POST", "/api/approve", "approve", string(approval), 200)
	d, err := impact.Explain(t.Context(), a.db, run, "SYN-003")
	if err != nil {
		t.Fatal(err)
	}
	request(t, s, "alice", "POST", "/api/runs/"+run+"/cases/SYN-003/clear", "clear", `{"reason":"Confirmed synthetic birthday"}`, 200)

	tr := outreach.Translator{Templates: outreach.Templates{Language: "ga", Text: map[string]string{"en": a.scheme.Templates.Text["en"]}}}
	if text, source := tr.Translate(t.Context()); text != "" || source != discovery.ManualTranslation {
		t.Fatalf("invalid templates translated to %q via %q", text, source)
	}
	draft, err := outreach.Review(t.Context(), a.db, tr, run, "SYN-003", d.DecisionID, nil)
	if err != nil || draft.Source != discovery.ManualTranslation || draft.Text != "" {
		t.Fatalf("manual draft %+v, err %v", draft, err)
	}
	if _, err := outreach.Review(t.Context(), a.db, tr, run, "SYN-003", d.DecisionID, &outreach.Approval{Digest: draft.Digest, Reviewer: "alice"}); !errors.Is(err, outreach.ErrUnavailable) {
		t.Fatalf("manual draft approved, err %v", err)
	}
}
