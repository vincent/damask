// Package testdb is the one way tests obtain a database. It opens the real
// SQLite database through [db.Open] (all migrations, WAL, busy_timeout,
// foreign keys, split writer/reader pools), so tests exercise the same schema
// and pragmas as production.
//
// Running every migration per test costs ~150 ms, so the first call in a
// process migrates a template database once and each [New] starts from a byte
// copy of it. Migrations are never skipped: [db.Open] still runs on the copy
// and finds nothing left to apply.
//
// This package deliberately imports only internal/db so that tests inside any
// package (including internal/queue, which internal/app imports) can use it
// without an import cycle. To get the production repositories, use
// [damask/server/internal/testdb/stores]; to insert rows, use
// [damask/server/internal/testdb/fx].
package testdb

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"damask/server/internal/db"
)

var (
	templateOnce sync.Once
	templateData []byte
	errTemplate  error
)

// template returns the bytes of a fully migrated, cleanly closed database.
func template() ([]byte, error) {
	templateOnce.Do(func() {
		dir, err := os.MkdirTemp("", "damask-testdb-")
		if err != nil {
			errTemplate = err
			return
		}
		defer os.RemoveAll(dir)
		path := filepath.Join(dir, "template.db")
		d, err := db.Open(path)
		if err != nil {
			errTemplate = err
			return
		}
		// Close checkpoints the WAL, leaving everything in the main file.
		if errTemplate = d.Close(); errTemplate != nil {
			return
		}
		templateData, errTemplate = os.ReadFile(path)
	})
	return templateData, errTemplate
}

// New returns a migrated database, private to the test, that is closed and
// removed on test cleanup.
func New(t testing.TB) *db.DB {
	t.Helper()
	data, err := template()
	if err != nil {
		t.Fatalf("testdb: build template: %v", err)
	}
	path := filepath.Join(t.TempDir(), "test.db")
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("testdb: write database: %v", err)
	}
	d, err := db.Open(path)
	if err != nil {
		t.Fatalf("testdb: open: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}
