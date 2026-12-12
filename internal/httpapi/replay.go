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
	tests, err := read("internal/evalrun/testdata/tests.json")
	if err != nil {
		return err
	}
	a.extractor = agent.Client{APIKey: "replay", Transport: agent.Replay(next), Archive: documents.Archive(dir)}
	source := digest(excerpt)
	draft := a.extractor.Extract(ctx, a.monitor, source)
	if draft.Status != agent.Reviewed || draft.Candidate == nil {
		return errors.New("unverified replay amendment")
	}
	// An approved replay may already have advanced main. In that case
	// reference the immutable original parent rather than reseeding.
	branch := "candidate/pmjay/" + draft.Candidate.EffectiveFrom + "-" + source
	c, err := a.history.Candidate(ctx, branch)
	if errors.Is(err, sql.ErrNoRows) {
		raw, err := read("testdata/rules/old-policy.json")
		if err != nil {
			return err
		}
		baseline, err := policy.Parse(raw)
		if err != nil {
			return err
		}
		c.BaseCommit, err = a.history.Seed(ctx, "pmjay", baseline)
		if err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	a.candidate, err = a.history.Propose(ctx, "pmjay", c.BaseCommit, source, *draft.Candidate, tests)
	if err != nil {
		return err
	}
	a.translator = outreach.Replay()
	a.runner.Provider = &impact.ReplayProvider{}
	if err := a.runner.Recover(ctx); err != nil {
		return err
	}
	return a.openApproval(ctx, dir)
}

func (a *API) workload(id string) impact.Workload {
	c := a.candidate
	inputs := evalrun.Inputs{evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests, evalrun.CasesFile: a.cases}
	pins := map[string]string{impact.EvaluatorFile: digest(a.evaluator)}
	for k, v := range inputs {
		pins[k] = digest(v)
	}
	return impact.Workload{ID: id, BaseCommit: c.BaseCommit, CandidateCommit: c.CandidateCommit, Evaluator: a.evaluator, Inputs: inputs, SHA256: pins}
}
