// Package history stores versioned policy data only. Private decisions and
// execution records belong in the separate operations database.
package history

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"

	_ "github.com/dolthub/doltlite-driver"
)

// Store serializes the entire checkout/edit/restore sequence, including
// approved reads. Never expose the underlying pool to a request handler.
type Store struct {
	db     *sql.DB
	mu     sync.Mutex
	suites map[string]string // trusted suite digest by scheme
}

func Open(ctx context.Context, path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("history: empty policy database path")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("doltlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.onMain(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='policies'").Scan(&exists); err != nil {
			return err
		}
		if exists != 0 {
			return nil
		}
		if _, err := tx.ExecContext(ctx, "CREATE TABLE policies (scheme TEXT PRIMARY KEY NOT NULL, policy_json TEXT NOT NULL, fixtures_json TEXT NOT NULL)"); err != nil {
			return err
		}
		_, err := commit(ctx, tx, "Initialize policy history")
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// onMain starts and finishes on the approved branch. A transaction pins
// the connection and rolls back both edits and branch changes on failure.
func (s *Store) onMain(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkoutMain(ctx, tx); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := checkoutMain(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func checkoutMain(ctx context.Context, tx *sql.Tx) error {
	var branch string
	if err := tx.QueryRowContext(ctx, "SELECT active_branch()").Scan(&branch); err != nil {
		return err
	}
	if branch == "main" {
		return nil
	}
	_, err := tx.ExecContext(ctx, "SELECT dolt_checkout('main')")
	return err
}

func commit(ctx context.Context, tx *sql.Tx, message string) (string, error) {
	var hash string
	err := tx.QueryRowContext(ctx, "SELECT dolt_commit('-A','-m',?)", message).Scan(&hash)
	return hash, err
}

// Empty reports whether main holds no approved policy.
func (s *Store) Empty(ctx context.Context) (bool, error) {
	var n int
	err := s.onMain(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM policies").Scan(&n)
	})
	return n == 0, err
}

// Approved returns one scheme from main, independently of candidate edits.
func (s *Store) Approved(ctx context.Context, scheme string) (policy, fixtures []byte, err error) {
	err = s.onMain(ctx, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT policy_json,fixtures_json FROM policies WHERE scheme=?", scheme).Scan(&policy, &fixtures)
	})
	return
}
