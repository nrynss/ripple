package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/nrynss/ripple/internal/outreach"
)

// Shared by the UI and scoped draft-only assistant tool.
func (a *API) draftOutreach(ctx context.Context, user Reviewer, runID, caseID, decisionID string) (outreach.Draft, error) {
	if _, err := a.ownedRun(ctx, user, runID); err != nil {
		return outreach.Draft{}, err
	}
	return outreach.Review(ctx, a.db, outreach.Replay(), runID, caseID, decisionID, nil)
}

func (a *API) outreach(w http.ResponseWriter, r *http.Request, user Reviewer) {
	ctx := r.Context()
	id, caseID := r.PathValue("id"), r.PathValue("case")
	var req struct {
		DecisionID string `json:"decision_id"`
		Digest     string `json:"digest"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.DecisionID == "" {
		http.Error(w, "invalid draft request", 400)
		return
	}
	if _, err := a.ownedRun(ctx, user, id); err != nil {
		http.NotFound(w, r)
		return
	}
	var approval *outreach.Approval
	if r.Pattern == "POST /api/runs/{id}/cases/{case}/outreach/approve" {
		approval = &outreach.Approval{Digest: req.Digest, Reviewer: user.ID}
	}
	draft, err := outreach.Review(ctx, a.db, outreach.Replay(), id, caseID, req.DecisionID, approval)
	if err != nil {
		http.Error(w, "draft unavailable or changed", 409)
		return
	}
	respond(w, 200, draft)
}
