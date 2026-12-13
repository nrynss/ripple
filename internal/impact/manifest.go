package impact

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nrynss/keel/sqlite"
	"github.com/nrynss/ripple/internal/evalrun"
)

// Manifest stays in private operations storage. Project only the case and
// summary fields authorized for a particular reviewer.
type Manifest struct {
	RunID, BaseCommit, CandidateCommit             string
	EvaluatorSHA256, DatasetSHA256, EvaluationDate string
	OutputSHA256, Mode                             string
	Report                                         evalrun.Report
}

var ErrUnverified = errors.New("impact: no matching verified manifest")

func (r *Runner) mode() string {
	switch r.Provider.(type) {
	case *ReplayProvider:
		return "replay"
	case *Sandcovery:
		return "live"
	default:
		return "fixture"
	}
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Bind the run's identity and exact input set before allocating. The results
// are absent until both the remote artifact and the offline evaluation agree.
func (m Manifest) binding() string {
	data, _ := json.Marshal([]string{m.Report.Scheme, m.Report.SchemeVersion, m.Report.InputSHA256[evalrun.SchemeFile], m.RunID, m.BaseCommit, m.CandidateCommit, m.EvaluatorSHA256, m.DatasetSHA256, m.EvaluationDate, m.Mode, m.OutputSHA256,
		m.Report.InputSHA256[evalrun.OldPolicyFile], m.Report.InputSHA256[evalrun.NewPolicyFile], m.Report.InputSHA256[evalrun.TestsFile], m.Report.InputSHA256[evalrun.CasesFile]})
	return digest(data)
}

func (r *Runner) manifest(w Workload, report evalrun.Report) Manifest {
	return Manifest{RunID: w.ID, BaseCommit: w.BaseCommit, CandidateCommit: w.CandidateCommit, EvaluatorSHA256: w.SHA256[EvaluatorFile], DatasetSHA256: w.SHA256[evalrun.CasesFile], EvaluationDate: report.EvaluationDate, Mode: r.mode(), Report: report}
}

const manifestsTable = `CREATE TABLE IF NOT EXISTS run_manifests (
 run_id TEXT PRIMARY KEY NOT NULL REFERENCES runs(id),
 mode TEXT NOT NULL,
 binding_sha256 TEXT NOT NULL,
 report_json BLOB
)`

func (r *Runner) reserve(ctx context.Context, w Workload, report evalrun.Report) error {
	tx, err := r.DB.BeginWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, manifestsTable); err != nil {
		return err
	}
	m := r.manifest(w, report)
	// Pin the expected offline digest independently of the provider output.
	expected, err := json.Marshal(report)
	if err != nil {
		return err
	}
	m.OutputSHA256 = digest(expected)
	res, err := tx.ExecContext(ctx, `INSERT INTO runs
 (id,base_commit,candidate_commit,evaluator_sha256,dataset_sha256,evaluation_date,status,cleanup_status,started_at)
 VALUES (?,?,?,?,?,?,'allocating','unknown',?) ON CONFLICT(id) DO NOTHING`,
		m.RunID, m.BaseCommit, m.CandidateCommit, m.EvaluatorSHA256, m.DatasetSHA256, m.EvaluationDate, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrRunExists
	}
	// Checked while holding the only writer, so no run can slip past an earlier one
	// that ended without confirmed cleanup.
	var blocked bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1"+unresolved+")", m.Mode, stamp(time.Now().Add(-runLimit))).Scan(&blocked); err != nil {
		return err
	} else if blocked || len(r.unsaved()) != 0 {
		return ErrUnresolved
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO run_manifests(run_id,mode,binding_sha256) VALUES(?,?,?)`, m.RunID, m.Mode, m.binding()); err != nil {
		return err
	}
	return tx.Commit()
}

func passed(report evalrun.Report) bool {
	return report.Status == evalrun.Pass && report.Validation == evalrun.Pass && report.Tests == evalrun.Pass && report.Comparison != nil
}

// Verify requires byte-for-byte parity with the canonical offline evaluator.
// This checks the complete schema, IDs, citations, traces and verdicts, and
// rejects duplicate JSON keys, extra fields and changes to any input hash.
func (r *Runner) Verify(ctx context.Context, w Workload, result Execution) (Manifest, error) {
	if result.Status != "collected" || result.ExitCode != 0 || result.SandboxID == "" || result.CleanupErr != nil || len(result.Artifact) == 0 || len(result.Artifact) > evalrun.MaxBytes {
		return Manifest{}, ErrUnverified
	}
	_, report, err := w.prepare()
	if err != nil || !passed(report) {
		return Manifest{}, ErrUnverified
	}
	canonical, err := json.Marshal(report)
	if err != nil || !bytes.Equal(canonical, result.Artifact) {
		return Manifest{}, ErrUnverified
	}
	m := r.manifest(w, report)
	m.OutputSHA256 = digest(canonical)

	tx, err := r.DB.BeginWrite(ctx)
	if err != nil {
		return Manifest{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE runs SET status='verified'
 WHERE id=? AND base_commit=? AND candidate_commit=? AND evaluator_sha256=? AND dataset_sha256=?
 AND evaluation_date=? AND output_sha256=? AND sandbox_id=? AND status='collected'
 AND cleanup_status='destroyed' AND finished_at IS NOT NULL`, m.RunID, m.BaseCommit, m.CandidateCommit, m.EvaluatorSHA256, m.DatasetSHA256, m.EvaluationDate, m.OutputSHA256, result.SandboxID)
	if err != nil {
		return Manifest{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return Manifest{}, ErrUnverified
	}
	res, err = tx.ExecContext(ctx, `UPDATE run_manifests SET report_json=? WHERE run_id=? AND mode=? AND binding_sha256=? AND report_json IS NULL`, canonical, m.RunID, m.Mode, m.binding())
	if err != nil {
		return Manifest{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return Manifest{}, ErrUnverified
	}
	if err := tx.Commit(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// LoadManifest is read-only and fails closed for absent or damaged records,
// and for runs recorded before reports named their scheme.
// Approval must also compare pinned hashes with current candidate and inputs.
func LoadManifest(ctx context.Context, db *sqlite.DB, id string) (Manifest, error) {
	return loadManifest(ctx, db, id, false)
}

// LoadForDisplay also accepts the historical format for an already active
// decision. Never use this path for a new approval or a pending intent.
func LoadForDisplay(ctx context.Context, db *sqlite.DB, id string) (Manifest, error) {
	return loadManifest(ctx, db, id, true)
}

func loadManifest(ctx context.Context, db *sqlite.DB, id string, history bool) (Manifest, error) {
	var m Manifest
	var data []byte
	var binding string
	err := db.Reader().QueryRowContext(ctx, `SELECT r.id,r.base_commit,r.candidate_commit,r.evaluator_sha256,r.dataset_sha256,
 r.evaluation_date,r.output_sha256,m.mode,m.binding_sha256,m.report_json
 FROM runs r JOIN run_manifests m ON m.run_id=r.id
 WHERE r.id=? AND r.status='verified' AND r.cleanup_status='destroyed' AND r.finished_at IS NOT NULL
 AND r.sandbox_id<>'' AND length(m.report_json) BETWEEN 1 AND ?`, id, evalrun.MaxBytes).Scan(&m.RunID, &m.BaseCommit, &m.CandidateCommit, &m.EvaluatorSHA256, &m.DatasetSHA256, &m.EvaluationDate, &m.OutputSHA256, &m.Mode, &binding, &data)
	if err != nil {
		return Manifest{}, errors.Join(ErrUnverified, err)
	}
	if digest(data) != m.OutputSHA256 || json.Unmarshal(data, &m.Report) != nil || !passed(m.Report) || m.Report.EvaluationDate != m.EvaluationDate || m.Report.InputSHA256[evalrun.CasesFile] != m.DatasetSHA256 {
		return Manifest{}, ErrUnverified
	}
	if m.Report.Scheme == "" {
		if !history || !m.legacyActive(ctx, db, binding) {
			return Manifest{}, ErrUnverified
		}
	} else if m.binding() != binding {
		return Manifest{}, ErrUnverified
	}
	return m, nil
}
