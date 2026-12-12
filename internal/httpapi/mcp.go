package httpapi

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/mcp"
)

// Assistant clients get their own credential. Never give an MCP client the
// reviewer's UI password, which would also authorize human-only routes.
func (a *API) configureMCP(tokens map[string]string) error {
	handlers := make(map[[32]byte]http.Handler, len(tokens))
	for id, secret := range tokens {
		hash := sha256.Sum256([]byte(secret))
		if _, ok := a.reviewers[id]; !ok || len(secret) < 32 || !token.MatchString(secret) || handlers[hash] != nil {
			return errors.New("invalid MCP credentials")
		}
		for _, password := range a.reviewers {
			if password == secret {
				return errors.New("MCP credentials must differ from UI credentials")
			}
		}
		handlers[hash] = mcp.Handler(a.mode, a.tools(Reviewer{Tenant: a.tenant, ID: id}))
	}
	a.assistant = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		handler := handlers[sha256.Sum256([]byte(secret))]
		if !ok || handler == nil {
			w.Header().Set("WWW-Authenticate", `Bearer realm="Ripple MCP"`)
			http.Error(w, "assistant token required", 401)
			return
		}
		if r.Header.Get("Origin") != "" {
			http.Error(w, "browser access disabled", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		handler.ServeHTTP(w, r)
	})
	return nil
}

func (a *API) tools(user Reviewer) mcp.Tools {
	return mcp.Tools{
		Schemes: func(context.Context) (any, error) {
			if !a.hasAmendment() {
				return []string{}, nil
			}
			return []string{a.current().Scheme}, nil
		},
		Refresh: func(ctx context.Context) (any, error) {
			if _, err := a.monitor.Refresh(ctx); err != nil {
				return nil, mcp.Unavailable("the official source could not be checked")
			}
			return a.monitor.History(ctx)
		},
		Pending: func(ctx context.Context) (any, error) {
			state, err := a.reviewState(ctx, user)
			if err != nil {
				return nil, err
			}
			pending := []map[string]string{}
			if state.Status == "pending" || state.Status == "blocked" {
				pending = append(pending, map[string]string{"scheme": a.current().Scheme, "candidate_commit": a.current().CandidateCommit, "status": state.Status})
			}
			return pending, nil
		},
		Diff: func(context.Context) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			return a.current(), nil
		},
		Impact: func(ctx context.Context) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			view, err := a.impactFor(ctx, user)
			if err != nil || view.RunID == "" {
				return nil, impact.ErrUnverified
			}
			return map[string]any{"run_id": view.RunID, "counts": view.Counts, "active": view.Active, "mode": a.mode}, nil
		},
		Stale: func(ctx context.Context) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			view, err := a.impactFor(ctx, user)
			if err != nil || !view.Active {
				return nil, impact.ErrInactive
			}
			held := slices.DeleteFunc(view.Cases, func(row impact.CaseRow) bool { return !row.Held })
			return map[string]any{"run_id": view.RunID, "cases": held}, nil
		},
		History: func(ctx context.Context) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			state, err := a.reviewState(ctx, user)
			if err != nil {
				return nil, err
			}
			c := state.Candidate
			return map[string]any{"scheme": c.Scheme, "base_commit": c.BaseCommit, "candidate_commit": c.CandidateCommit, "status": state.Status, "baseline": c.OldPolicy, "candidate": c.NewPolicy}, nil
		},
		Explain: func(ctx context.Context, input mcp.Case) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			view, err := a.caseFor(ctx, user, input.RunID, input.CaseID)
			if err != nil {
				return nil, err
			}
			// Keep birth dates and the private clearance audit out of assistant context.
			e := view.Explanation
			return map[string]any{"run_id": view.RunID, "case": e.CaseRow, "old": e.Old, "new": e.New, "old_evidence": e.OldEvidence, "new_evidence": e.NewEvidence, "hold_reason": e.HoldReason}, nil
		},
		Draft: func(ctx context.Context, input mcp.Draft) (any, error) {
			if !a.hasAmendment() {
				return nil, noAmendment
			}
			d, err := a.draftOutreach(ctx, user, input.RunID, input.CaseID, input.DecisionID)
			if err != nil {
				return nil, err
			}
			return map[string]string{"case_id": d.CaseID, "language": d.Language, "source": d.Source, "text": d.Text}, nil
		},
	}
}
