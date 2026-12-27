package stores_test

import (
	"testing"

	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

func TestNew_RepositoriesSeeFixtures(t *testing.T) {
	d, s := stores.New(t)
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{Name: "Acme"})
	got, err := s.Workspace.GetByID(t.Context(), ws.ID)
	if err != nil {
		t.Fatalf("repository does not see fixture: %v", err)
	}
	if got.Name != "Acme" {
		t.Fatalf("Name = %q, want Acme", got.Name)
	}
}
