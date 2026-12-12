package store

import (
	"errors"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/nrynss/keel/sqlite"
)

func TestFailedMigrationRollsBackAndCanRetry(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "operations.sqlite")
	broken := fstest.MapFS{
		"001_operations.sql": {Data: []byte("CREATE TABLE monitor_state(id INT); INVALID SQL;")},
	}
	if db, err := open(ctx, path, broken); db != nil || !errors.Is(err, sqlite.ErrMigration) {
		t.Fatalf("expected failed migration, got %v, %v", db, err)
	}
	// A partial table would block CREATE, and a stray ledger entry would
	// skip the real migration and leave the application without its tables.
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, table := range []string{"monitor_state", "decisions", "runs", "approvals"} {
		var n int
		if err := db.Reader().QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
}
