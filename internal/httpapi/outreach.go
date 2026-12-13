package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"

	"github.com/nrynss/ripple/internal/outreach"
)

// Shared by the UI and scoped draft-only assistant tool. The owned run gates
// the scheme: a run owned under another scheme is not found here, and draft
// rows are keyed by that run's decision, so no cross-scheme draft can surface.
func (a *API) draftOutreach(ctx context.Context, st *schemeState, user Reviewer, runID, caseID, decisionID string) (outreach.Draft, error) {
	if _, err := a.ownedRun(ctx, st, user, runID); err != nil {
		return outreach.Draft{}, err
	}
	return outreach.Review(ctx, a.db, st.translator, runID, caseID, decisionID, nil)
}

func (a *API) outreach(w http.ResponseWriter, r *http.Request, user Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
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
	if _, err := a.ownedRun(ctx, st, user, id); err != nil {
		http.NotFound(w, r)
		return
	}
	var approval *outreach.Approval
	if r.Pattern == "POST /api/runs/{id}/cases/{case}/outreach/approve" {
		approval = &outreach.Approval{Digest: req.Digest, Reviewer: user.ID}
	}
	draft, err := outreach.Review(ctx, a.db, st.translator, id, caseID, req.DecisionID, approval)
	if err != nil {
		http.Error(w, "draft unavailable or changed", 409)
		return
	}
	respond(w, 200, draft)
}
