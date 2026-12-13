package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"

	"github.com/nrynss/ripple/internal/agent"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/history"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/monitor"
	"github.com/nrynss/ripple/internal/outreach"
	"github.com/nrynss/ripple/internal/policy"
)

func digest(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

// prepareReplay uses only the fixed public release and synthetic cases. It
// cannot allocate a live sandbox or contact an inference provider. The
// replay provider itself is installed once at the API level in Open.
func (a *API) prepareReplay(ctx context.Context, st *schemeState) error {
	recorded, err := st.scheme.Recording()
	if err != nil {
		return err
	}
	st.monitor, err = monitor.New(ctx, monitor.Config{DB: a.db, Directory: a.directory, Clock: recorded.Clock, Replay: true, Transport: recorded.Transport, Source: st.scheme.Source()})
	if err != nil {
		return err
	}
	if _, err = st.monitor.Refresh(ctx); err != nil {
		return err
	}
	st.archive = documents.Archive(a.directory)
	instructions := st.scheme.Instructions()
	st.extractor = agent.Client{Instructions: instructions, APIKey: "replay", Transport: agent.Replay(instructions, recorded.Rule), Archive: st.archive}
	source := digest(recorded.Source)
	draft := st.extractor.Extract(ctx, st.monitor, source, "")
	if draft.Status != agent.Reviewed || draft.Candidate == nil {
		return errors.New("unverified replay amendment")
	}
	c, err := st.propose(ctx, source, *draft.Candidate)
	if err != nil {
		return err
	}
	st.translator = outreach.Replay(st.scheme.Templates)
	// Check the exact passage against the reviewed fixture.
	reviewed, err := policy.Parse(recorded.Rule)
	if err != nil {
		return err
	}
	next, err := a.prepareApproval(ctx, st, c, "", func(_ context.Context, e policy.Evidence) error {
		if e != reviewed.Evidence["expansion"] {
			return history.ErrPreview
		}
		return a.quoted(st, e)
	})
	if err != nil {
		return err
	}
	st.amendment.Store(next)
	return nil
}

// propose commits a reviewed draft beside the earlier rule. An approved
// amendment may already have advanced main. In that case reference the
// immutable original parent rather than reseeding.
func (st *schemeState) propose(ctx context.Context, source string, p policy.Policy) (history.Candidate, error) {
	a := st.api()
	c, err := a.history.Candidate(ctx, "candidate/"+st.scheme.ID+"/"+p.EffectiveFrom+"-"+source)
	if errors.Is(err, sql.ErrNoRows) {
		if c.BaseCommit, err = a.history.Seed(ctx, st.scheme.ID, st.scheme.Baseline); err != nil {
			return c, err
		}
	} else if err != nil {
		return c, err
	}
	base := c.BaseCommit
	c, err = a.history.Propose(ctx, st.scheme.ID, base, source, p, st.scheme.Tests)
	if a.mode == ModeLive && errors.Is(err, history.ErrCandidateConflict) {
		// The model read this release differently before. Keep both readings.
		c, err = a.history.Revise(ctx, st.scheme.ID, base, source, p, st.scheme.Tests)
	}
	return c, err
}

func (a *API) workload(id string) impact.Workload {
	st := a.active()
	return a.workloadOf(st, st.current(), id)
}

func (a *API) workloadOf(st *schemeState, c history.Candidate, id string) impact.Workload {
	inputs := evalrun.Inputs{evalrun.SchemeFile: st.scheme.Manifest, evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: st.scheme.Cases}
	pins := map[string]string{impact.EvaluatorFile: digest(a.evaluator)}
	for k, v := range inputs {
		pins[k] = digest(v)
	}
	return impact.Workload{ID: id, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit, Evaluator: a.evaluator, Inputs: inputs, SHA256: pins}
}
