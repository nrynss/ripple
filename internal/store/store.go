// Package store owns private operational records. Policy version control
// lives in internal/history, on a separate file and database driver.
package store

import (
	"context"
	"embed"
	"io/fs"

	"github.com/nrynss/keel/sqlite"
)

//go:embed *.sql
var migrations embed.FS

// Open creates or upgrades the operational database. The caller closes it.
func Open(ctx context.Context, path string) (*sqlite.DB, error) {
	return open(ctx, path, migrations)
}

func open(ctx context.Context, path string, files fs.FS) (*sqlite.DB, error) {
	db, err := sqlite.Open(ctx, sqlite.Config{Path: path})
	if err != nil {
		return nil, err
	}
	if err := sqlite.Migrate(ctx, db, "ripple", files); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
