// Package stores builds the production repositories over a fresh test
// database. It imports internal/app, so it can only be used from external test
// packages (package foo_test) or packages that internal/app does not import.
// Internal tests that internal/app depends on should use [testdb.New] plus the
// one or two constructors they need (for example reposqlc.NewTagRepo(d)).
package stores

import (
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/db"
	"damask/server/internal/testdb"
)

// New returns a fresh migrated test database and the production repositories
// built over it by [app.NewStores].
func New(t testing.TB) (*db.DB, app.Stores) {
	t.Helper()
	d := testdb.New(t)
	return d, app.NewStores(d)
}
