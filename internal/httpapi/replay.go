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
// cannot allocate a live sandbox or contact an inference provider.
func (a *API) prepareReplay(ctx context.Context, dir string) error {
	recorded, err := a.scheme.Recording()
	if err != nil {
		return err
	}
	a.monitor, err = monitor.New(ctx, monitor.Config{DB: a.db, Directory: dir, Clock: recorded.Clock, Replay: true, Transport: recorded.Transport, Source: a.scheme.Source()})
	if err != nil {
		return err
	}
	if _, err = a.monitor.Refresh(ctx); err != nil {
		return err
	}
	a.archive = documents.Archive(dir)
	instructions := a.scheme.Instructions()
	a.extractor = agent.Client{Instructions: instructions, APIKey: "replay", Transport: agent.Replay(instructions, recorded.Rule), Archive: a.archive}
	source := digest(recorded.Source)
	draft := a.extractor.Extract(ctx, a.monitor, source, "")
	if draft.Status != agent.Reviewed || draft.Candidate == nil {
		return errors.New("unverified replay amendment")
	}
	c, err := a.propose(ctx, source, *draft.Candidate)
	if err != nil {
		return err
	}
	a.translator = outreach.Replay(a.scheme.Templates)
	a.runner.Provider = &impact.ReplayProvider{}
	if err := a.runner.Recover(ctx); err != nil {
		return err
	}
	// Check the exact passage against the reviewed fixture.
	reviewed, err := policy.Parse(recorded.Rule)
	if err != nil {
		return err
	}
	return a.openApproval(ctx, c, "", func(_ context.Context, e policy.Evidence) error {
		if e != reviewed.Evidence["expansion"] {
			return history.ErrPreview
		}
		return a.quoted(e)
	})
}

// propose commits a reviewed draft beside the earlier rule. An approved
// amendment may already have advanced main. In that case reference the
// immutable original parent rather than reseeding.
func (a *API) propose(ctx context.Context, source string, p policy.Policy) (history.Candidate, error) {
	c, err := a.history.Candidate(ctx, "candidate/"+a.scheme.ID+"/"+p.EffectiveFrom+"-"+source)
	if errors.Is(err, sql.ErrNoRows) {
		if c.BaseCommit, err = a.history.Seed(ctx, a.scheme.ID, a.scheme.Baseline); err != nil {
			return c, err
		}
	} else if err != nil {
		return c, err
	}
	base := c.BaseCommit
	c, err = a.history.Propose(ctx, a.scheme.ID, base, source, p, a.scheme.Tests)
	if a.mode == ModeLive && errors.Is(err, history.ErrCandidateConflict) {
		// The model read this release differently before. Keep both readings.
		c, err = a.history.Revise(ctx, a.scheme.ID, base, source, p, a.scheme.Tests)
	}
	return c, err
}

func (a *API) workload(id string) impact.Workload { return a.workloadOf(a.current(), id) }

func (a *API) workloadOf(c history.Candidate, id string) impact.Workload {
	inputs := evalrun.Inputs{evalrun.SchemeFile: a.scheme.Manifest, evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: a.scheme.Cases}
	pins := map[string]string{impact.EvaluatorFile: digest(a.evaluator)}
	for k, v := range inputs {
		pins[k] = digest(v)
	}
	return impact.Workload{ID: id, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit, Evaluator: a.evaluator, Inputs: inputs, SHA256: pins}
}
