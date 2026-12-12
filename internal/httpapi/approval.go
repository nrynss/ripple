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
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
)

// quoted reads the archived bytes again and checks that they hold the passage.
func (a *API) quoted(e policy.Evidence) error {
	b, err := a.archive.Read(e.SourceSHA256)
	if err != nil || !strings.Contains(string(b), e.Passage) {
		return history.ErrPreview
	}
	return nil
}

// suiteDate is the fixed date on which every synthetic case is evaluated.
func (a *API) suiteDate() (string, error) {
	var suite struct {
		Date string `json:"evaluation_date"`
	}
	err := json.Unmarshal(a.tests, &suite)
	return suite.Date, err
}

// openApproval makes a proposed amendment reviewable. verify checks its public
// evidence against the archive, and runs again on approval. The baseline is
// the same synthetic assumption in both modes. confirmedBy names the person who
// supplied the effective date, if the release did not.
func (a *API) openApproval(ctx context.Context, c history.Candidate, confirmedBy string, verify func(context.Context, policy.Evidence) error) error {
	raw, err := ripple.Replay.ReadFile("testdata/policy/evidence.json")
	if err != nil {
		return err
	}
	if _, err = a.archive.Put(raw); err != nil {
		return err
	}
	old, err := earlier()
	if err != nil {
		return err
	}
	date, err := a.suiteDate()
	if err != nil {
		return err
	}
	activator := &history.Activator{
		History: a.history, DB: a.db, Now: time.Now,
		Inputs: func(context.Context) (history.Pins, error) {
			return history.Pins{EvaluatorSHA256: digest(a.evaluator), DatasetSHA256: digest(a.cases), EvaluationDate: date, Mode: a.mode}, nil
		},
		VerifyEvidence: func(ctx context.Context, e policy.Evidence) error {
			if e == old.Evidence["baseline"] {
				return a.quoted(e)
			}
			return verify(ctx, e)
		},
	}
	if err := activator.Reconcile(ctx); err != nil {
		return err
	}
	id, err := a.activeRunOf(ctx, c)
	if err != nil {
		return err
	}
	if id != "" {
		if err := impact.Apply(ctx, a.db, c.Scheme, a.workloadOf(c, id)); err != nil {
			return err
		}
	}
	a.amendment.Store(&amendment{c, activator, confirmedBy})
	return nil
}

type reviewState struct {
	Candidate history.Candidate `json:"candidate"`
	Reviewer  string            `json:"reviewer"`
	Latest    string            `json:"latest"`
	Status    string            `json:"status"`
	// DatedBy supplied the effective date, which the release may not state.
	DatedBy string `json:"dated_by,omitempty"`
}

func (a *API) reviewState(ctx context.Context, u Reviewer) (reviewState, error) {
	open := a.amendment.Load()
	if open == nil {
		return reviewState{Reviewer: u.ID, Status: "none"}, nil
	}
	c := open.candidate
	state := reviewState{Candidate: c, Reviewer: u.ID, DatedBy: open.datedBy}
	// A preview of a draft that was since replaced says nothing about this one.
	err := a.db.Reader().QueryRowContext(ctx, `SELECT id FROM preview_owners WHERE tenant=? AND reviewer=? AND NOT EXISTS(SELECT 1 FROM runs WHERE runs.id=preview_owners.id AND candidate_commit<>?) ORDER BY rowid DESC LIMIT 1`, u.Tenant, u.ID, c.CandidateCommit).Scan(&state.Latest)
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
			if open.activator.VerifyEvidence(ctx, e) != nil {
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
	approval, err := a.amendment.Load().activator.Approve(ctx, history.Reviewer{ID: u.ID, Authenticated: true, Human: true}, req)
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
