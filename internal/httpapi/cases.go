package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"

	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
	"github.com/nrynss/ripple/internal/scheme"
)

func (a *API) activeRun(ctx context.Context, st *schemeState) (string, error) {
	return a.activeRunOf(ctx, st.current())
}

func (a *API) activeRunOf(ctx context.Context, c history.Candidate) (string, error) {
	var id string
	err := a.db.Reader().QueryRowContext(ctx, `SELECT a.run_id FROM approvals a JOIN active_policies p ON a.id=p.approval_id AND a.merged_commit=p.active_commit WHERE p.scheme=? AND a.id=? AND a.status='active'`, c.Scheme, c.CandidateCommit).Scan(&id)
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
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	view, err := a.impactFor(r.Context(), st, u)
	if errors.Is(err, noAmendment) {
		http.Error(w, noAmendment.Error(), 404)
		return
	}
	if err != nil {
		status := 503
		if errors.Is(err, impact.ErrUnverified) {
			status = 409
		}
		http.Error(w, "impact unavailable", status)
		return
	}
	respond(w, 200, view)
}

func (a *API) impactFor(ctx context.Context, st *schemeState, u Reviewer) (impactView, error) {
	if !st.hasAmendment() {
		return impactView{}, noAmendment
	}
	active, err := a.activeRun(ctx, st)
	if err != nil {
		return impactView{}, errors.New("unavailable")
	}
	id := active
	if id == "" {
		state, err := a.reviewState(ctx, st, u)
		if err != nil {
			return impactView{}, errors.New("unavailable")
		}
		id = state.Latest
	}
	snap, err := a.ownedRun(ctx, st, u, id)
	if err != nil || snap.Status != "done" {
		return impactView{}, nil
	}
	m, err := impact.LoadForDisplay(ctx, a.db, id)
	if err != nil || m.CandidateCommit != st.current().CandidateCommit || m.DatasetSHA256 != digest(st.scheme.Cases) {
		return impactView{}, impact.ErrUnverified
	}
	comparison := m.Report.Comparison
	view := impactView{RunID: id, Active: id == active}
	if view.Active {
		view.CaseSummary, err = impact.Summary(ctx, a.db, id)
		if err != nil || !maps.Equal(comparison.Counts, view.Counts) {
			return impactView{}, errors.New("unavailable")
		}
	} else {
		view.Counts = comparison.Counts
		for _, c := range comparison.Changes {
			view.Cases = append(view.Cases, impact.CaseRow{ID: c.ID, Group: c.Group})
		}
	}
	return view, nil
}

type caseView struct {
	RunID string  `json:"run_id"`
	Birth *string `json:"date_of_birth"`
	// Guidance is the scheme's reviewer follow-up advice, when its adapter
	// supplies any. It describes the family, not the run, so preview and
	// active runs carry the same guidance.
	Guidance *scheme.Guidance `json:"guidance,omitempty"`
	impact.Explanation
}

func (a *API) caseDetail(w http.ResponseWriter, r *http.Request, u Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	view, err := a.caseFor(r.Context(), st, u, r.PathValue("id"), r.PathValue("case"))
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			http.NotFound(w, r)
		case errors.Is(err, impact.ErrUnverified):
			http.Error(w, "invalid impact", 409)
		default:
			http.Error(w, "case unavailable", 503)
		}
		return
	}
	respond(w, 200, view)
}
func (a *API) caseFor(ctx context.Context, st *schemeState, u Reviewer, id, caseID string) (caseView, error) {
	current := st.current() // one draft throughout, even if it is replaced
	snap, err := a.ownedRun(ctx, st, u, id)
	if err != nil || snap.Status != "done" {
		return caseView{}, sql.ErrNoRows
	}
	m, err := impact.LoadForDisplay(ctx, a.db, id)
	if err != nil || m.CandidateCommit != current.CandidateCommit || m.DatasetSHA256 != digest(st.scheme.Cases) {
		return caseView{}, impact.ErrUnverified
	}
	active, err := a.activeRunOf(ctx, current)
	if err != nil {
		return caseView{}, errors.New("unavailable")
	}
	// Cases were validated against the manifest at Load, so the rows can be
	// read as plain facts for the scheme's guidance. Index alignment with
	// the comparison is still checked before any fact is trusted.
	var cases []map[string]any
	if json.Unmarshal(st.scheme.Cases, &cases) != nil {
		return caseView{}, errors.New("unavailable")
	}
	for i, c := range m.Report.Comparison.Changes {
		if c.ID != caseID {
			continue
		}
		if i >= len(cases) || cases[i]["id"] != caseID {
			return caseView{}, impact.ErrUnverified
		}
		view := caseView{RunID: id}
		if dob, ok := cases[i]["date_of_birth"].(string); ok {
			view.Birth = &dob
		}
		if guidance, ok := st.scheme.Guidance(cases[i]); ok {
			view.Guidance = &guidance
		}
		if active == id {
			view.Explanation, err = impact.Explain(ctx, a.db, id, caseID)
			if err != nil {
				return caseView{}, errors.New("unavailable")
			}
		} else {
			old, e1 := policy.Parse(current.OldPolicy)
			next, e2 := policy.Parse(current.NewPolicy)
			if e1 != nil || e2 != nil {
				return caseView{}, errors.New("unavailable")
			}
			view.ID, view.Group, view.Old, view.New = c.ID, c.Group, c.Old, c.New
			view.OldEvidence, view.NewEvidence = old.Evidence, next.Evidence
		}
		return view, nil
	}
	return caseView{}, sql.ErrNoRows
}

func (a *API) clearHold(w http.ResponseWriter, r *http.Request, u Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id, caseID := r.PathValue("id"), r.PathValue("case")
	if _, err := a.ownedRun(ctx, st, u, id); err != nil {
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
	active, err := a.activeRun(ctx, st)
	if err != nil || active != id || impact.ClearHold(ctx, a.db, id, caseID, u.ID, req.Reason) != nil {
		http.Error(w, "hold cannot be cleared", 409)
		return
	}
	respond(w, 200, map[string]bool{"cleared": true})
}
