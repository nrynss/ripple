package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"

	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
)

func (a *API) activeRun(ctx context.Context) (string, error) {
	var id string
	err := a.db.Reader().QueryRowContext(ctx, `SELECT a.run_id FROM approvals a JOIN active_policies p ON a.id=p.approval_id AND a.merged_commit=p.active_commit WHERE p.scheme=? AND a.id=? AND a.status='active'`, a.candidate.Scheme, a.candidate.CandidateCommit).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

type impactView struct {
	RunID  string `json:"run_id"`
	Active bool   `json:"active"`
	impact.CaseSummary
}

// Prefer the approved run, even if the reviewer launched another preview.
// An approval never grants access to a different reviewer's preview.
func (a *API) impactSummary(w http.ResponseWriter, r *http.Request, u Reviewer) {
	ctx := r.Context()
	active, err := a.activeRun(ctx)
	if err != nil {
		http.Error(w, "impact unavailable", 503)
		return
	}
	id := active
	if id == "" {
		state, err := a.reviewState(ctx, u)
		if err != nil {
			http.Error(w, "impact unavailable", 503)
			return
		}
		id = state.Latest
	}
	snap, err := a.ownedRun(ctx, u, id)
	if err != nil || snap.Status != "done" {
		respond(w, 200, impactView{})
		return
	}
	m, err := impact.LoadManifest(ctx, a.db, id)
	if err != nil || m.CandidateCommit != a.candidate.CandidateCommit || m.DatasetSHA256 != digest(a.cases) {
		http.Error(w, "invalid impact", 409)
		return
	}
	comparison := m.Report.Comparison
	view := impactView{RunID: id, Active: id == active}
	if view.Active {
		view.CaseSummary, err = impact.Summary(ctx, a.db, id)
		if err != nil || !maps.Equal(comparison.Counts, view.Counts) {
			http.Error(w, "impact unavailable", 503)
			return
		}
	} else {
		view.Counts = comparison.Counts
		for _, c := range comparison.Changes {
			view.Cases = append(view.Cases, impact.CaseRow{ID: c.ID, Group: c.Group})
		}
	}
	respond(w, 200, view)
}

type caseView struct {
	RunID string  `json:"run_id"`
	Birth *string `json:"date_of_birth"`
	impact.Explanation
}

func (a *API) caseDetail(w http.ResponseWriter, r *http.Request, u Reviewer) {
	ctx := r.Context()
	id, caseID := r.PathValue("id"), r.PathValue("case")
	snap, err := a.ownedRun(ctx, u, id)
	if err != nil || snap.Status != "done" {
		http.NotFound(w, r)
		return
	}
	m, err := impact.LoadManifest(ctx, a.db, id)
	if err != nil || m.CandidateCommit != a.candidate.CandidateCommit || m.DatasetSHA256 != digest(a.cases) {
		http.Error(w, "invalid impact", 409)
		return
	}
	active, err := a.activeRun(ctx)
	if err != nil {
		http.Error(w, "impact unavailable", 503)
		return
	}
	var cases []struct {
		ID    string
		Birth *string `json:"date_of_birth"`
	}
	if json.Unmarshal(a.cases, &cases) != nil {
		http.Error(w, "case unavailable", 503)
		return
	}
	for i, c := range m.Report.Comparison.Changes {
		if c.ID != caseID {
			continue
		}
		if i >= len(cases) || cases[i].ID != caseID {
			http.Error(w, "case mismatch", 409)
			return
		}
		view := caseView{RunID: id, Birth: cases[i].Birth}
		if active == id {
			view.Explanation, err = impact.Explain(ctx, a.db, id, caseID)
			if err != nil {
				http.Error(w, "case unavailable", 503)
				return
			}
		} else {
			old, e1 := policy.Parse(a.candidate.OldPolicy)
			next, e2 := policy.Parse(a.candidate.NewPolicy)
			if e1 != nil || e2 != nil {
				http.Error(w, "evidence unavailable", 503)
				return
			}
			view.ID, view.Group, view.Old, view.New = c.ID, c.Group, c.Old, c.New
			view.OldEvidence, view.NewEvidence = old.Evidence, next.Evidence
		}
		respond(w, 200, view)
		return
	}
	http.NotFound(w, r)
}

func (a *API) clearHold(w http.ResponseWriter, r *http.Request, u Reviewer) {
	ctx := r.Context()
	id, caseID := r.PathValue("id"), r.PathValue("case")
	if _, err := a.ownedRun(ctx, u, id); err != nil {
		http.NotFound(w, r)
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid clearance", 400)
		return
	}
	active, err := a.activeRun(ctx)
	if err != nil || active != id || impact.ClearHold(ctx, a.db, id, caseID, u.ID, req.Reason) != nil {
		http.Error(w, "hold cannot be cleared", 409)
		return
	}
	respond(w, 200, map[string]bool{"cleared": true})
}
