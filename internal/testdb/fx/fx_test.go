package fx_test

import (
	"testing"

	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/testdb"
	"damask/server/internal/testdb/fx"
)

func TestFixtures_CreateParentsOnDemand(t *testing.T) {
	d := testdb.New(t)

	v := fx.Variant(t, d, fx.VariantOpts{})
	ver, err := d.RQ.GetVersionByID(t.Context(), dbgen.GetVersionByIDParams{
		ID:          v.AssetVersionID,
		WorkspaceID: v.WorkspaceID,
	})
	if err != nil {
		t.Fatalf("variant's version not inserted: %v", err)
	}
	if ver.ID != v.AssetVersionID || ver.WorkspaceID != v.WorkspaceID {
		t.Fatalf("version/variant mismatch: %+v vs %+v", ver, v)
	}

	f := fx.Folder(t, d, fx.FolderOpts{})
	if f.WorkspaceID == "" || f.ProjectID == "" {
		t.Fatalf("folder parents not created: %+v", f)
	}
	fx.User(t, d, fx.UserOpts{})
}

func TestFixtures_ExplicitIDs(t *testing.T) {
	d := testdb.New(t)
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{ID: "w1", Name: "Acme"})
	p := fx.Project(t, d, fx.ProjectOpts{WorkspaceID: ws.ID})
	a := fx.Asset(t, d, fx.AssetOpts{ID: "a1", WorkspaceID: ws.ID, ProjectID: &p.ID})
	if ws.ID != "w1" || ws.Name != "Acme" || a.ID != "a1" || *a.ProjectID != p.ID {
		t.Fatalf("unexpected rows: %+v %+v", ws, a)
	}
}

func TestForeignKeysEnforced(t *testing.T) {
	d := testdb.New(t)
	if _, err := d.Writer.ExecContext(t.Context(),
		`INSERT INTO projects (id, workspace_id, name) VALUES ('p', 'missing', 'P')`); err == nil {
		t.Fatal("expected a foreign key violation")
	}
}
