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

	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
)

// quoted reads the archived bytes again and checks that they hold the passage.
func (a *API) quoted(st *schemeState, e policy.Evidence) error {
	b, err := st.archive.Read(e.SourceSHA256)
	if err != nil || !strings.Contains(string(b), e.Passage) {
		return history.ErrPreview
	}
	return nil
}

// prepareApproval verifies a proposal before its caller publishes it. verify checks its public
// evidence against the archive, and runs again on approval. The earlier
// rule and its evidence come from the scheme in both modes. confirmedBy names the person who
// supplied the effective date, if the release did not.
func (a *API) prepareApproval(ctx context.Context, st *schemeState, c history.Candidate, confirmedBy string, verify func(context.Context, policy.Evidence) error) (*amendment, error) {
	for _, source := range st.scheme.Evidence {
		if _, err := st.archive.Put(source); err != nil {
			return nil, err
		}
	}
	activator := &history.Activator{
		History: a.history, DB: a.db, Now: time.Now,
		Inputs: func(context.Context) (history.Pins, error) {
			return history.Pins{EvaluatorSHA256: digest(a.evaluator), DatasetSHA256: digest(st.scheme.Cases), EvaluationDate: st.scheme.EvaluationDate, Mode: a.mode, SchemeSHA256: digest(st.scheme.Manifest)}, nil
		},
		VerifyEvidence: func(ctx context.Context, e policy.Evidence) error {
			if st.scheme.Established(e) {
				return a.quoted(st, e)
			}
			return verify(ctx, e)
		},
	}
	if err := activator.ReconcileScheme(ctx, st.scheme.ID); err != nil {
		return nil, err
	}
	id, err := a.activeRunOf(ctx, c)
	if err != nil {
		return nil, err
	}
	if id != "" {
		if err := impact.Apply(ctx, a.db, c.Scheme, a.workloadOf(st, c, id)); err != nil {
			return nil, err
		}
	}
	return &amendment{c, activator, confirmedBy}, nil
}

type reviewState struct {
	Candidate history.Candidate `json:"candidate"`
	Reviewer  string            `json:"reviewer"`
	Latest    string            `json:"latest"`
	Status    string            `json:"status"`
	// DatedBy supplied the effective date, which the release may not state.
	DatedBy string `json:"dated_by,omitempty"`
	// Revision is non-nil whenever the cited release was found in this
	// state's monitor, with Revised false when its text is still the latest.
	// Nil means the citation is not a monitored document here (legacy or
	// synthetic candidates), which approval's evidence checks still cover.
	Revision *revisionInfo `json:"revision,omitempty"`
}

func (a *API) reviewState(ctx context.Context, st *schemeState, u Reviewer) (reviewState, error) {
	open := st.amendment.Load()
	if open == nil {
		return reviewState{Reviewer: u.ID, Status: "none"}, nil
	}
	c := open.candidate
	state := reviewState{Candidate: c, Reviewer: u.ID, DatedBy: open.datedBy}
	// A preview of a draft that was since replaced says nothing about this one.
	err := a.db.Reader().QueryRowContext(ctx, `SELECT id FROM preview_owners WHERE tenant=? AND reviewer=? AND scheme=? AND NOT EXISTS(SELECT 1 FROM runs WHERE runs.id=preview_owners.id AND candidate_commit<>?) ORDER BY rowid DESC LIMIT 1`, u.Tenant, u.ID, st.scheme.ID, c.CandidateCommit).Scan(&state.Latest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return state, err
	}
	// Revision is reported for approved candidates too, so compute it before
	// the approval row below shortcuts the evidence checks. A revision
	// storage failure must not fail this read: the warning is advisory, so
	// review, MCP and impact reads proceed without revision information.
	// approve() recomputes revisionOf directly and fails closed there; that
	// gate, not this warning, is authoritative. This read deliberately
	// does not freeze revisions: a snapshot need not exclude a concurrent
	// record, because approve rechecks under the freeze below.
	revision, err := revisionOf(ctx, st, c)
	if err != nil {
		revision = nil
	}
	state.Revision = revision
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
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
	state, err := a.reviewState(r.Context(), st, u)
	if err != nil {
		http.Error(w, "review unavailable", 503)
		return
	}
	respond(w, 200, state)
}

func (a *API) approve(w http.ResponseWriter, r *http.Request, u Reviewer) {
	st, ok := a.boundState(w, r)
	if !ok {
		return
	}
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
	state, err := a.reviewState(ctx, st, u)
	if err != nil {
		http.Error(w, "review unavailable", 503)
		return
	}
	c := state.Candidate
	if state.Status != "pending" || req.RunID != state.Latest || req.Branch != c.Branch || req.BaseCommit != c.BaseCommit || req.CandidateCommit != c.CandidateCommit {
		http.Error(w, "review is stale or blocked", 409)
		return
	}
	s, err := a.ownedRun(ctx, st, u, req.RunID)
	if err != nil || s.Status != "done" {
		http.Error(w, "preview incomplete", 409)
		return
	}
	// Recheck the cited release now, not as the tab last saw it: a revision
	// monitored after this tab loaded must not be approved silently. The
	// refusal mutates nothing, so the draft stays pending and its audit
	// history is preserved for the reviewer to redraft from the new text.
	//
	// The check and the durable approval are atomic with respect to
	// monitored revisions: freezing revisions here means a monitor record
	// either committed before this check (and is seen above as revised)
	// or waits until the approval below is recorded. Approving under the
	// freeze makes no network calls: evidence verification reads the
	// local archive and monitor database, Established checks are
	// in-memory, and the rest is local history/operations writes.
	release := func() {}
	if st.monitor != nil {
		release = st.monitor.FreezeRevisions()
		defer release() // panic safety: never leak the write lock; Once absorbs the explicit releases below
	}
	revision, err := revisionOf(ctx, st, c)
	if err != nil {
		release()
		http.Error(w, "review unavailable", 503)
		return
	}
	if revision != nil && revision.Revised {
		release()
		http.Error(w, "the cited release has been revised since this draft; review the newer text before approval", 409)
		return
	}
	approval, err := st.amendment.Load().activator.Approve(ctx, history.Reviewer{ID: u.ID, Authenticated: true, Human: true}, req)
	// The approval decision is durable once Approve returns (or has
	// failed without recording one), so release before publishing
	// decisions: a revision landing during Apply cannot invalidate an
	// already-recorded approval, and Apply must not hold the freeze.
	release()
	if err != nil {
		http.Error(w, "approval unavailable", 409)
		return
	}
	if approval.Status == "active" {
		// Finish publishing decisions even if the reviewer closes this tab.
		applyCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if err := impact.Apply(applyCtx, a.db, c.Scheme, a.workloadOf(st, c, approval.RunID)); err != nil {
			http.Error(w, "approved, impact reconciliation pending", 503)
			return
		}
	}
	respond(w, 200, approval)
}
