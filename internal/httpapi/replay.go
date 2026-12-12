package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/nrynss/ripple"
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
	read := ripple.Replay.ReadFile
	excerpt, err := read("testdata/policy/pib-2069177.txt")
	if err != nil {
		return err
	}
	clock := func() time.Time { return time.Date(2024, 10, 30, 0, 0, 0, 0, time.UTC) }
	a.monitor, err = monitor.New(ctx, monitor.Config{DB: a.db, Directory: dir, Clock: clock, Replay: true, Transport: monitor.PMJAYReplay(excerpt, clock)})
	if err != nil {
		return err
	}
	if _, err = a.monitor.Refresh(ctx); err != nil {
		return err
	}
	next, err := read("testdata/rules/new-policy.json")
	if err != nil {
		return err
	}
	a.cases, err = read("testdata/cases/cases.json")
	if err != nil {
		return err
	}
	a.tests, err = read("internal/evalrun/testdata/tests.json")
	if err != nil {
		return err
	}
	a.archive = documents.Archive(dir)
	a.extractor = agent.Client{APIKey: "replay", Transport: agent.Replay(next), Archive: a.archive}
	source := digest(excerpt)
	draft := a.extractor.Extract(ctx, a.monitor, source, "")
	if draft.Status != agent.Reviewed || draft.Candidate == nil {
		return errors.New("unverified replay amendment")
	}
	c, err := a.propose(ctx, source, *draft.Candidate)
	if err != nil {
		return err
	}
	a.translator = outreach.Replay()
	a.runner.Provider = &impact.ReplayProvider{}
	if err := a.runner.Recover(ctx); err != nil {
		return err
	}
	// Check the exact passage against the reviewed fixture.
	reviewed, err := policy.Parse(next)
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

// propose commits a reviewed draft beside the synthetic baseline. An approved
// amendment may already have advanced main. In that case reference the
// immutable original parent rather than reseeding.
func (a *API) propose(ctx context.Context, source string, p policy.Policy) (history.Candidate, error) {
	c, err := a.history.Candidate(ctx, "candidate/pmjay/"+p.EffectiveFrom+"-"+source)
	if errors.Is(err, sql.ErrNoRows) {
		baseline, err := earlier()
		if err != nil {
			return c, err
		}
		if c.BaseCommit, err = a.history.Seed(ctx, "pmjay", baseline); err != nil {
			return c, err
		}
	} else if err != nil {
		return c, err
	}
	base := c.BaseCommit
	c, err = a.history.Propose(ctx, "pmjay", base, source, p, a.tests)
	if a.mode == ModeLive && errors.Is(err, history.ErrCandidateConflict) {
		// The model read this release differently before. Keep both readings.
		c, err = a.history.Revise(ctx, "pmjay", base, source, p, a.tests)
	}
	return c, err
}

// earlier is the synthetic rule in force before the amendment, in both modes.
func earlier() (policy.Policy, error) {
	raw, err := ripple.Replay.ReadFile("testdata/rules/old-policy.json")
	if err != nil {
		return policy.Policy{}, err
	}
	return policy.Parse(raw)
}

func (a *API) workload(id string) impact.Workload { return a.workloadOf(a.current(), id) }

func (a *API) workloadOf(c history.Candidate, id string) impact.Workload {
	inputs := evalrun.Inputs{evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: a.cases}
	pins := map[string]string{impact.EvaluatorFile: digest(a.evaluator)}
	for k, v := range inputs {
		pins[k] = digest(v)
	}
	return impact.Workload{ID: id, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit, Evaluator: a.evaluator, Inputs: inputs, SHA256: pins}
}
