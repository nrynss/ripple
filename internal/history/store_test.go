package history

import (
	"context"
	"database/sql"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nrynss/ripple/internal/store"
)

func TestCoexistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	policyPath := filepath.Join(dir, "policy.doltlite")
	opsPath := filepath.Join(dir, "operations.sqlite")
	history, err := Open(ctx, policyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	ops, err := store.Open(ctx, opsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ops.Close()
	if _, err := ops.Writer().ExecContext(ctx, "INSERT INTO monitor_state(source_url,etag) VALUES('fixture','v1')"); err != nil {
		t.Fatal(err)
	}
	if err := history.onMain(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "INSERT INTO policies VALUES ('pmjay','{}','[]')"); err != nil {
			return err
		}
		_, err := commit(ctx, tx, "Baseline")
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Force a reader to queue while the candidate is checked out. It must
	// never observe the candidate even if its commit has already succeeded.
	type result struct {
		value string
		err   error
	}
	read := make(chan result, 1)
	var candidate string
	err = history.onMain(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SELECT dolt_checkout('-b','candidate/pmjay/demo')"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE policies SET policy_json='{"age":70}' WHERE scheme='pmjay'`); err != nil {
			return err
		}
		var err error
		candidate, err = commit(ctx, tx, "Senior expansion")
		if err != nil {
			return err
		}
		before := history.db.Stats().WaitCount
		go func() {
			policy, _, err := history.Approved(ctx, "pmjay")
			read <- result{string(policy), err}
		}()
		for history.db.Stats().WaitCount == before {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-read:
				return errors.New("approved read bypassed serialization")
			default:
				runtime.Gosched()
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := <-read; got.err != nil || got.value != "{}" {
		t.Fatalf("approved read during checkout: %+v", got)
	}

	err = history.onMain(ctx, func(tx *sql.Tx) error {
		var modified int
		if err := tx.QueryRowContext(ctx, "SELECT rows_modified FROM dolt_diff_stat('main',?) WHERE table_name='policies'", candidate).Scan(&modified); err != nil {
			return err
		}
		if modified != 1 {
			return errors.New("expected one changed policy")
		}
		var merged string
		if err := tx.QueryRowContext(ctx, "SELECT dolt_merge('candidate/pmjay/demo')").Scan(&merged); err != nil {
			return err
		}
		if merged == "" || merged != candidate {
			return errors.New("expected fast-forward merge")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := history.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ops.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(ctx, policyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	policy, fixtures, err := reopened.Approved(ctx, "pmjay")
	if err != nil || string(policy) != `{"age":70}` || string(fixtures) != "[]" {
		t.Fatalf("merged policy: %q %q %v", policy, fixtures, err)
	}
	db, err := store.Open(ctx, opsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var etag string
	if err := db.Reader().QueryRowContext(ctx, "SELECT etag FROM monitor_state WHERE source_url='fixture'").Scan(&etag); err != nil || etag != "v1" {
		t.Fatalf("etag: %q %v", etag, err)
	}
}

func TestCheckoutRollback(t *testing.T) {
	ctx := t.Context()
	history, err := Open(ctx, filepath.Join(t.TempDir(), "policy.doltlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer history.Close()
	failure := errors.New("failed after checkout")
	err = history.onMain(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SELECT dolt_checkout('-b','failed')"); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO policies VALUES ('pmjay','{}','[]')"); err != nil {
			return err
		}
		return failure
	})
	if !errors.Is(err, failure) {
		t.Fatal(err)
	}
	if _, _, err := history.Approved(ctx, "pmjay"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("failed edit visible: %v", err)
	}
}

func TestEvaluatorBuildWithoutCGO(t *testing.T) {
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", filepath.Join(t.TempDir(), "ripple-eval"), "../../cmd/ripple-eval")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline evaluator build: %v\n%s", err, out)
	}
}
