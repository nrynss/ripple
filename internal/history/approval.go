package history

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/documents"
	"github.com/nrynss/ripple/internal/evalrun"
	"github.com/nrynss/ripple/internal/impact"
	"github.com/nrynss/ripple/internal/policy"
)

var (
	ErrReviewer = errors.New("history: authenticated human reviewer required")
	ErrPreview  = errors.New("history: verified preview no longer matches review")
)

// Reviewer comes from server-side authorization for this specific branch
// and run. It must never be decoded from the HTTP request body.
type Reviewer struct {
	ID                   string
	Authenticated, Human bool
}

type ApprovalRequest struct {
	RunID           string `json:"run_id"`
	Branch          string `json:"branch"`
	BaseCommit      string `json:"base_commit"`
	CandidateCommit string `json:"candidate_commit"`
}

type Approval struct {
	ID            string `json:"id"`
	RunID         string `json:"run_id"`
	Reviewer      string `json:"reviewer"`
	Status        string `json:"status"`
	EffectiveDate string `json:"effective_date"`
	MergedCommit  string `json:"merged_commit,omitempty"`
}

// Pins must be resolved from current server-side inputs, independently
// of the historical manifest. Replay and live approvals are distinct.
type Pins struct {
	EvaluatorSHA256, DatasetSHA256, EvaluationDate, Mode string
	SchemeSHA256                                         string
}

type Activator struct {
	History *Store
	DB      *sqlite.DB
	Now     func() time.Time
	Inputs  func(context.Context) (Pins, error)
	// VerifyEvidence checks the passage, location and digest against the archive.
	VerifyEvidence func(context.Context, policy.Evidence) error
}

type intent struct {
	Approval
	Branch, Scheme, Base, Candidate, Prior, Output string
	Pins
}

func (a *Activator) init(ctx context.Context) error {
	if a.History == nil || a.DB == nil || a.Now == nil || a.Inputs == nil || a.VerifyEvidence == nil {
		return ErrPreview
	}
	_, err := a.DB.Writer().ExecContext(ctx, `
 CREATE TABLE IF NOT EXISTS activation_intents (
 approval_id TEXT PRIMARY KEY NOT NULL REFERENCES approvals(id),
 scheme TEXT NOT NULL, branch TEXT NOT NULL,
 base_commit TEXT NOT NULL, candidate_commit TEXT NOT NULL UNIQUE,
 prior_active TEXT NOT NULL, output_sha256 TEXT NOT NULL,
 evaluator_sha256 TEXT NOT NULL, dataset_sha256 TEXT NOT NULL,
 evaluation_date TEXT NOT NULL, mode TEXT NOT NULL
 );
 CREATE TABLE IF NOT EXISTS active_policies (
 scheme TEXT PRIMARY KEY NOT NULL, active_commit TEXT NOT NULL,
 approval_id TEXT REFERENCES approvals(id)
 );`)
	return err
}

// Acquire locks in history -> operations order. The Keel writer excludes
// run mutations while LoadManifest uses its separate reader pool.
func (a *Activator) locked(ctx context.Context, fn func(history, ops *sql.Tx) error) error {
	return a.History.onMain(ctx, func(history *sql.Tx) error {
		ops, err := a.DB.BeginWrite(ctx)
		if err != nil {
			return err
		}
		defer ops.Rollback()
		if err := fn(history, ops); err != nil {
			return err
		}
		return ops.Commit()
	})
}

func (a *Activator) verify(ctx context.Context, history *sql.Tx, i intent) error {
	c, err := a.History.readCandidate(ctx, history, i.Branch)
	if err != nil {
		return err
	}
	if c.BaseCommit != i.Base || c.CandidateCommit != i.Candidate || c.Scheme != i.Scheme {
		return ErrPreview
	}
	pins, err := a.Inputs(ctx)
	if err != nil {
		return err
	}
	// The stored intent has no column for the scheme manifest. Its output digest
	// covers the report, which names the scheme and the manifest's digest.
	i.SchemeSHA256 = pins.SchemeSHA256
	if pins.SchemeSHA256 == "" || pins != i.Pins || (pins.Mode != "replay" && pins.Mode != "live") {
		return ErrPreview
	}
	m, err := impact.LoadManifest(ctx, a.DB, i.RunID)
	if err != nil {
		return err
	}
	if m.BaseCommit != i.Base || m.CandidateCommit != i.Candidate || m.OutputSHA256 != i.Output ||
		m.EvaluatorSHA256 != pins.EvaluatorSHA256 || m.DatasetSHA256 != pins.DatasetSHA256 ||
		m.EvaluationDate != pins.EvaluationDate || m.Mode != pins.Mode ||
		m.Report.Scheme != i.Scheme || m.Report.InputSHA256[evalrun.SchemeFile] != pins.SchemeSHA256 {
		return ErrPreview
	}
	for name, data := range map[string][]byte{evalrun.OldPolicyFile: c.OldPolicy, evalrun.NewPolicyFile: c.NewPolicy, evalrun.TestsFile: c.Tests} {
		if m.Report.InputSHA256[name] != documents.Digest(data) {
			return ErrPreview
		}
	}
	for _, data := range [][]byte{c.OldPolicy, c.NewPolicy} {
		p, err := policy.Parse(data)
		if err != nil {
			return err
		}
		for _, e := range p.Evidence {
			if err := a.VerifyEvidence(ctx, e); err != nil {
				return err
			}
		}
	}
	next, err := policy.Parse(c.NewPolicy)
	if err != nil || next.EffectiveFrom != i.EffectiveDate || next.EffectiveUntil != "" && a.Now().Format(time.DateOnly) >= next.EffectiveUntil {
		return ErrPreview
	}
	return nil
}

func (a *Activator) Approve(ctx context.Context, r Reviewer, req ApprovalRequest) (Approval, error) {
	if err := a.prepare(ctx, r, req); err != nil {
		return Approval{}, err
	}
	result, err := a.resume(ctx, req.CandidateCommit)
	if result.Status == "stale" {
		return Approval{}, ErrStaleBase
	}
	return result, err
}

// Persist the human decision before any merge. An identical retry resumes
// the original decision and cannot create another approval event.
func (a *Activator) prepare(ctx context.Context, r Reviewer, req ApprovalRequest) error {
	if !r.Authenticated || !r.Human || strings.TrimSpace(r.ID) == "" {
		return ErrReviewer
	}
	if err := a.init(ctx); err != nil {
		return err
	}
	parts := candidateBranch.FindStringSubmatch(req.Branch)
	if parts == nil {
		return ErrPreview
	}
	return a.locked(ctx, func(history, ops *sql.Tx) error {
		existing, err := loadIntent(ctx, ops, req.CandidateCommit)
		if err == nil {
			if existing.Reviewer != r.ID || existing.RunID != req.RunID || existing.Branch != req.Branch || existing.Base != req.BaseCommit {
				return ErrPreview
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		main, err := head(ctx, history, "main")
		if err != nil {
			return err
		}
		if main != req.BaseCommit {
			// Another scheme advancing main stales this candidate only when
			// it changed this scheme's own row since the base.
			unchanged, err := schemeUnchanged(ctx, history, parts[1], req.BaseCommit)
			if err != nil {
				return err
			}
			if !unchanged {
				return ErrStaleBase
			}
		}
		var pending int
		if err := ops.QueryRowContext(ctx, `SELECT COUNT(*) FROM approvals a JOIN activation_intents i ON i.approval_id=a.id
 WHERE a.status='intent' OR (a.status='scheduled' AND i.scheme=?)`, parts[1]).Scan(&pending); err != nil {
			return err
		}
		if pending != 0 {
			return errors.New("history: reconcile pending activation first")
		}
		m, err := impact.LoadManifest(ctx, a.DB, req.RunID)
		if err != nil {
			return err
		}
		i := intent{Approval: Approval{ID: req.CandidateCommit, Reviewer: r.ID, RunID: req.RunID, EffectiveDate: parts[2]},
			Branch: req.Branch, Scheme: parts[1], Base: req.BaseCommit, Candidate: req.CandidateCommit, Output: m.OutputSHA256,
			Pins: Pins{EvaluatorSHA256: m.EvaluatorSHA256, DatasetSHA256: m.DatasetSHA256, EvaluationDate: m.EvaluationDate, Mode: m.Mode}}
		if err := a.verify(ctx, history, i); err != nil {
			return err
		}
		if _, err := ops.ExecContext(ctx, "INSERT INTO active_policies(scheme,active_commit) VALUES(?,?) ON CONFLICT(scheme) DO NOTHING", i.Scheme, i.Base); err != nil {
			return err
		}
		if err := ops.QueryRowContext(ctx, "SELECT active_commit FROM active_policies WHERE scheme=?", i.Scheme).Scan(&i.Prior); err != nil {
			return err
		}
		if _, err := ops.ExecContext(ctx, `INSERT INTO approvals(id,run_id,reviewer,approved_at,effective_date,status) VALUES(?,?,?,?,?,'intent')`, i.ID, i.RunID, r.ID, a.Now().UTC().Format(time.RFC3339Nano), i.EffectiveDate); err != nil {
			return err
		}
		_, err = ops.ExecContext(ctx, `INSERT INTO activation_intents(approval_id,scheme,branch,base_commit,candidate_commit,prior_active,output_sha256,evaluator_sha256,dataset_sha256,evaluation_date,mode) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			i.ID, i.Scheme, i.Branch, i.Base, i.Candidate, i.Prior, i.Output, i.EvaluatorSHA256, i.DatasetSHA256, i.EvaluationDate, i.Mode)
		return err
	})
}
