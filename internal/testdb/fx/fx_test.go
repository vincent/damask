package fx_test

import (
	"testing"
	"time"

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

func TestVersion_CurrentAndDeleted(t *testing.T) {
	d := testdb.New(t)
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{DuplicateDetectionMode: "block"})
	if ws.DuplicateDetectionMode != "block" {
		t.Fatalf("DuplicateDetectionMode: got %q", ws.DuplicateDetectionMode)
	}
	a := fx.Asset(t, d, fx.AssetOpts{WorkspaceID: ws.ID})
	v1 := fx.Version(t, d, fx.VersionOpts{AssetID: a.ID, WorkspaceID: ws.ID, VersionNum: 1})
	fx.Version(t, d, fx.VersionOpts{AssetID: a.ID, WorkspaceID: ws.ID, VersionNum: 2, NotCurrent: true, Deleted: true})

	got, err := d.RQ.GetAssetByID(t.Context(), dbgen.GetAssetByIDParams{ID: a.ID, WorkspaceID: ws.ID})
	if err != nil {
		t.Fatalf("get asset: %v", err)
	}
	if got.CurrentVersionID == nil || *got.CurrentVersionID != v1.ID {
		t.Errorf("current_version_id: got %v, want %s", got.CurrentVersionID, v1.ID)
	}
	n, err := d.RQ.CountActiveVersions(t.Context(), a.ID)
	if err != nil {
		t.Fatalf("count versions: %v", err)
	}
	if n != 1 {
		t.Errorf("active versions: got %d, want 1 (the other is soft-deleted)", n)
	}
}

func TestVariant_ThumbnailAndCreatedAt(t *testing.T) {
	d := testdb.New(t)
	thumb := "t/thumb.jpg"
	size := int64(42)
	at := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	v := fx.Variant(t, d, fx.VariantOpts{ThumbnailKey: &thumb, Size: &size, IsShared: true, CreatedAt: at})

	got, err := d.RQ.GetVariantByID(t.Context(), dbgen.GetVariantByIDParams{ID: v.ID, WorkspaceID: v.WorkspaceID})
	if err != nil {
		t.Fatalf("get variant: %v", err)
	}
	if got.ThumbnailKey == nil || *got.ThumbnailKey != thumb || got.Size == nil || *got.Size != size ||
		got.IsShared != 1 {
		t.Errorf("unexpected variant: %+v", got)
	}
	if !got.CreatedAt.Equal(at) {
		t.Errorf("created_at: got %q", got.CreatedAt)
	}
}

func TestWorkflowAndRun_Defaults(t *testing.T) {
	d := testdb.New(t)
	run := fx.WorkflowRun(t, d, fx.WorkflowRunOpts{})

	var status, wfID string
	var enabled int
	err := d.Reader.QueryRowContext(t.Context(),
		`SELECT r.status, w.id, w.enabled FROM workflow_runs r JOIN workflows w ON w.id = r.workflow_id WHERE r.id = ?`,
		run).Scan(&status, &wfID, &enabled)
	if err != nil {
		t.Fatalf("run and its parent workflow not inserted: %v", err)
	}
	if status != "pending" || enabled != 1 {
		t.Errorf("defaults: status=%q enabled=%d, want pending and enabled", status, enabled)
	}

	off := fx.Workflow(t, d, fx.WorkflowOpts{Disabled: true})
	if err = d.Reader.QueryRowContext(t.Context(), `SELECT enabled FROM workflows WHERE id = ?`, off.ID).
		Scan(&enabled); err != nil {
		t.Fatal(err)
	}
	if enabled != 0 {
		t.Errorf("Disabled workflow has enabled=%d", enabled)
	}
}

func TestMemberAndEvents(t *testing.T) {
	d := testdb.New(t)
	ws := fx.Workspace(t, d, fx.WorkspaceOpts{})
	u := fx.User(t, d, fx.UserOpts{})
	fx.Member(t, d, fx.MemberOpts{WorkspaceID: ws.ID, UserID: u.ID, Role: "owner"})
	a := fx.Asset(t, d, fx.AssetOpts{WorkspaceID: ws.ID})
	p := fx.Project(t, d, fx.ProjectOpts{WorkspaceID: ws.ID})
	fx.AssetEvent(
		t,
		d,
		fx.EventOpts{WorkspaceID: ws.ID, EntityID: a.ID, UserID: &u.ID, CreatedAt: "2024-01-01 00:00:00"},
	)
	fx.ProjectEvent(t, d, fx.EventOpts{WorkspaceID: ws.ID, EntityID: p.ID})
	fx.WorkspaceEvent(t, d, fx.EventOpts{WorkspaceID: ws.ID, EntityType: "recipe", EntityID: "rcp-1"})

	for table, want := range map[string]int{
		"workspace_members": 1, "asset_events": 1, "project_events": 1, "workspace_events": 1,
	} {
		var n int
		if err := d.Reader.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM "+table).Scan(&n); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if n != want {
			t.Errorf("%s rows: got %d, want %d", table, n, want)
		}
	}
}

func TestUser_OptionalColumns(t *testing.T) {
	d := testdb.New(t)

	plain := fx.User(t, d, fx.UserOpts{})
	if plain.AuthMethods != `["password"]` || plain.PendingEmail != nil || plain.AvatarStorageKey != nil {
		t.Fatalf("defaults wrong: %+v", plain)
	}

	pending, avatar := "new@example.com", "avatars/u.webp"
	u := fx.User(t, d, fx.UserOpts{AuthMethods: "[]", PendingEmail: &pending, AvatarStorageKey: &avatar})
	if u.AuthMethods != "[]" {
		t.Errorf("AuthMethods = %q, want []", u.AuthMethods)
	}
	if u.PendingEmail == nil || *u.PendingEmail != pending {
		t.Errorf("PendingEmail = %v, want %q", u.PendingEmail, pending)
	}
	if u.AvatarStorageKey == nil || *u.AvatarStorageKey != avatar {
		t.Errorf("AvatarStorageKey = %v, want %q", u.AvatarStorageKey, avatar)
	}
}

func TestWorkspace_VersionRetentionCount(t *testing.T) {
	d := testdb.New(t)

	ws := fx.Workspace(t, d, fx.WorkspaceOpts{VersionRetentionCount: 7})
	got, err := d.RQ.GetWorkspaceByID(t.Context(), ws.ID)
	if err != nil {
		t.Fatalf("GetWorkspaceByID: %v", err)
	}
	if got.VersionRetentionCount != 7 {
		t.Fatalf("VersionRetentionCount = %d, want 7", got.VersionRetentionCount)
	}
}
