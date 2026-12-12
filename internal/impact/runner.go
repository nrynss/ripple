// Package impact runs and reconciles policy evaluations against synthetic cases.
package impact

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nrynss/keel/sandbox"
	"github.com/nrynss/keel/sandbox/sandcovery"
	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/evalrun"
)

const EvaluatorFile = "ripple-eval"

// The provider destroys a sandbox at this age, even if Ripple is gone.
const sandboxTTL = 3 * time.Minute

var ErrRunExists = errors.New("impact: run already recorded, inspect its status")

type Runner struct {
	DB       *sqlite.DB
	Provider sandbox.Provider
}

func NewSandcovery(db *sqlite.DB, cfg sandcovery.Config) (*Runner, error) {
	provider, err := NewSandcoveryProvider(cfg)
	if err != nil {
		return nil, err
	}
	return &Runner{DB: db, Provider: provider}, nil
}

// Workload is assembled by the host. SHA256 pins the trusted evaluator and
// four reviewed input files by name, independently of the staged bytes.
type Workload struct {
	ID, BaseCommit, CandidateCommit string
	Evaluator                       []byte
	Inputs                          evalrun.Inputs
	SHA256                          map[string]string
}

// Execution is private to the host. Collected artifacts still require
// manifest validation, regardless of a zero exit code.
type Execution struct {
	SandboxID  string
	Status     string
	ExitCode   int
	Artifact   []byte
	CleanupErr error
}

func (w Workload) prepare() (sandbox.Request, evalrun.Report, error) {
	req := sandbox.Request{Argv: []string{"./" + EvaluatorFile, "run"}, Outputs: []string{evalrun.ResultsFile}}
	if strings.TrimSpace(w.ID) == "" || strings.TrimSpace(w.BaseCommit) == "" || strings.TrimSpace(w.CandidateCommit) == "" || len(w.Inputs) != 4 || len(w.SHA256) != 5 {
		return req, evalrun.Report{}, errors.New("impact: incomplete workload")
	}
	inputs := evalrun.Inputs{}
	for _, name := range append([]string{EvaluatorFile}, evalrun.InputNames()...) {
		data := w.Inputs[name]
		if name == EvaluatorFile {
			data = w.Evaluator
		}
		if len(data) == 0 || len(data) > evalrun.MaxBytes {
			return req, evalrun.Report{}, fmt.Errorf("impact: invalid size for %s", name)
		}
		data = bytes.Clone(data)
		if fmt.Sprintf("%x", sha256.Sum256(data)) != w.SHA256[name] {
			return req, evalrun.Report{}, fmt.Errorf("impact: digest mismatch for %s", name)
		}
		req.Inputs = append(req.Inputs, sandbox.File{Path: name, Data: data, Executable: name == EvaluatorFile})
		if name != EvaluatorFile {
			inputs[name] = data
		}
	}
	// Apply the evaluator's strict transport and synthetic-only checks before
	// any upload. Even a rejected policy must produce a remote structured verdict.
	offline, err := evalrun.Run(inputs)
	return req, offline, err
}

// Run reserves the run ID before any allocation. An ambiguous failure is never
// retried. It blocks later runs until Reconcile accounts for its sandbox.
// Keel joins cleanup failures into err. Always inspect Execution.CleanupErr
// separately. Only fixed stage names may go to a public progress stream.
func (r *Runner) Run(ctx context.Context, w Workload, progress func(string)) (Execution, error) {
	result := Execution{ExitCode: -1}
	if r.DB == nil || r.Provider == nil {
		return result, errors.New("impact: missing operations store or provider")
	}
	req, offline, err := w.prepare()
	if err != nil {
		return result, err
	}
	if progress == nil {
		progress = func(string) {}
	}
	var running sync.Once
	runner, err := sandbox.NewRunner(sandbox.Config{
		Provider: r.Provider, Timeout: 2 * time.Minute, CleanupTimeout: 20 * time.Second, TTL: sandboxTTL,
		MaxInputBytes: evalrun.MaxBytes, MaxOutputBytes: 64 << 10, MaxArtifactBytes: evalrun.MaxBytes,
		OnID: func(ctx context.Context, id string) error {
			if strings.TrimSpace(id) == "" {
				return errors.New("impact: missing sandbox ID")
			}
			save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := r.update(save, `UPDATE runs SET sandbox_id=?, status='running', cleanup_status='pending' WHERE id=? AND status='allocating'`, id, w.ID); err != nil {
				return err
			}
			progress("staging")
			return nil
		},
		OnOutput: func(sandbox.Stream, []byte) { running.Do(func() { progress("running") }) },
	})
	if err != nil {
		return result, err
	}
	if err := r.reserve(ctx, w, offline); err != nil {
		return result, err
	}
	raw, err := runner.Run(ctx, req)
	result = Execution{SandboxID: raw.ID, ExitCode: raw.ExitCode, CleanupErr: raw.CleanupErr, Status: "unknown"}
	cleanup := "unknown"
	if raw.ID != "" {
		cleanup = "destroyed"
		if raw.CleanupErr != nil {
			cleanup = "pending"
		}
	}
	var digest string
	switch {
	case errors.Is(err, sandbox.ErrExited) && raw.ExitCode > 0:
		result.Status = "exited"
	case raw.ExitCode == 0 && len(raw.Artifacts) == 1 && len(raw.Artifacts[0].Data) > 0:
		result.Status = "collected"
		result.Artifact = raw.Artifacts[0].Data
		digest = fmt.Sprintf("%x", sha256.Sum256(result.Artifact))
	case raw.ExitCode == 0:
		err = errors.Join(err, errors.New("impact: missing results"))
	}
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	// Create may return a known ID alongside an error without invoking OnID.
	saveErr := r.update(finish, `UPDATE runs SET sandbox_id=NULLIF(?,''), status=?, cleanup_status=?,
 output_sha256=NULLIF(?,''), finished_at=? WHERE id=? AND status IN ('allocating','running')`,
		raw.ID, result.Status, cleanup, digest, time.Now().UTC().Format(time.RFC3339Nano), w.ID)
	if saveErr == nil && result.Status == "collected" {
		progress("collected")
	}
	return result, errors.Join(err, saveErr)
}

func (r *Runner) update(ctx context.Context, query string, args ...any) error {
	res, err := r.DB.Writer().ExecContext(ctx, query, args...)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("impact: run no longer active")
	}
	return nil
}
