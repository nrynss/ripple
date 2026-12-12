package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nrynss/ripple"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
)

// Replay is a single pinned amendment. Check the exact location and passage
// against the reviewed fixture, and read the archived bytes again on approval.
func (a *API) openApproval(ctx context.Context, dir string) error {
	archive := documents.Archive(dir)
	baseline, err := ripple.Replay.ReadFile("testdata/policy/evidence.json")
	if err != nil {
		return err
	}
	if _, err = archive.Put(baseline); err != nil {
		return err
	}
	raw, err := ripple.Replay.ReadFile("testdata/rules/new-policy.json")
	if err != nil {
		return err
	}
	reviewed, err := policy.Parse(raw)
	if err != nil {
		return err
	}
	a.activator = &history.Activator{
		History: a.history, DB: a.db, Now: time.Now,
		Inputs: func(context.Context) (history.Pins, error) {
			return history.Pins{EvaluatorSHA256: digest(a.evaluator), DatasetSHA256: digest(a.cases), EvaluationDate: reviewed.EffectiveFrom, Mode: a.mode}, nil
		},
		VerifyEvidence: func(_ context.Context, e policy.Evidence) error {
			if e != reviewed.Evidence["baseline"] && e != reviewed.Evidence["expansion"] {
				return history.ErrPreview
			}
			b, err := archive.Read(e.SourceSHA256)
			if err != nil || !strings.Contains(string(b), e.Passage) {
				return history.ErrPreview
			}
			return nil
		},
	}
	if err := a.activator.Reconcile(ctx); err != nil {
		return err
	}
	id, err := a.activeRun(ctx)
	if err != nil || id == "" {
		return err
	}
	return impact.Apply(ctx, a.db, a.candidate.Scheme, a.workload(id))
}

type reviewState struct {
	Candidate history.Candidate `json:"candidate"`
	Reviewer  string            `json:"reviewer"`
	Latest    string            `json:"latest"`
	Status    string            `json:"status"`
}

func (a *API) reviewState(ctx context.Context, u Reviewer) (reviewState, error) {
	c := a.candidate
	state := reviewState{Candidate: c, Reviewer: u.ID}
	if !a.hasAmendment() {
		state.Status = "none"
		return state, nil
	}
	err := a.db.Reader().QueryRowContext(ctx, `SELECT id FROM preview_owners WHERE tenant=? AND reviewer=? ORDER BY rowid DESC LIMIT 1`, u.Tenant, u.ID).Scan(&state.Latest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}
	err = a.db.Reader().QueryRowContext(ctx, `SELECT status FROM approvals WHERE id=?`, c.CandidateCommit).Scan(&state.Status)
	if !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}
	state.Status = "pending"
	for _, raw := range [][]byte{c.OldPolicy, c.NewPolicy} {
		p, err := policy.Parse(raw)
		if err != nil {
			state.Status = "blocked"
			break
		}
		for _, e := range p.Evidence {
			if a.activator.VerifyEvidence(ctx, e) != nil {
				state.Status = "blocked"
				break
			}
		}
	}
	return state, nil
}

func (a *API) review(w http.ResponseWriter, r *http.Request, u Reviewer) {
	state, err := a.reviewState(r.Context(), u)
	if err != nil {
		http.Error(w, "review unavailable", 503)
		return
	}
	respond(w, 200, state)
}

func (a *API) approve(w http.ResponseWriter, r *http.Request, u Reviewer) {
	var req history.ApprovalRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF || req.RunID == "" {
		http.Error(w, "invalid approval", 400)
		return
	}
	// Serialize with new preview reservations. Only the latest owned run can
	// transition this candidate, even across reloads or two simultaneous tabs.
	a.mu.Lock()
	defer a.mu.Unlock()
	ctx := r.Context()
	state, err := a.reviewState(ctx, u)
	if err != nil {
		http.Error(w, "review unavailable", 503)
		return
	}
	c := state.Candidate
	if state.Status != "pending" || req.RunID != state.Latest || req.Branch != c.Branch || req.BaseCommit != c.BaseCommit || req.CandidateCommit != c.CandidateCommit {
		http.Error(w, "review is stale or blocked", 409)
		return
	}
	s, err := a.ownedRun(ctx, u, req.RunID)
	if err != nil || s.Status != "done" {
		http.Error(w, "preview incomplete", 409)
		return
	}
	approval, err := a.activator.Approve(ctx, history.Reviewer{ID: u.ID, Authenticated: true, Human: true}, req)
	if err != nil {
		http.Error(w, "approval unavailable", 409)
		return
	}
	if approval.Status == "active" {
		// Finish publishing decisions even if the reviewer closes this tab.
		applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := impact.Apply(applyCtx, a.db, c.Scheme, a.workload(approval.RunID)); err != nil {
			http.Error(w, "approved, impact reconciliation pending", 503)
			return
		}
	}
	respond(w, 200, approval)
}
