package service_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/audit"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// assetEnv is the real database behind an asset service, with workspaces
// ws_1, ws_A, ws_B and ws_other, and in ws_1 the project proj_1 holding the
// folders folder_1, folder_2 and folder_42.
type assetEnv struct {
	d    *db.DB
	st   app.Stores
	stor storage.Storage
}

func newAssetEnv(t *testing.T) assetEnv {
	t.Helper()
	d, st := stores.New(t)
	for _, id := range []string{"ws_1", "ws_A", "ws_B", "ws_other"} {
		fx.Workspace(t, d, fx.WorkspaceOpts{ID: id})
	}
	fx.Project(t, d, fx.ProjectOpts{ID: "proj_1", WorkspaceID: "ws_1"})
	for _, id := range []string{"folder_1", "folder_2", "folder_42"} {
		fx.Folder(t, d, fx.FolderOpts{ID: id, WorkspaceID: "ws_1", ProjectID: "proj_1"})
	}
	stor, err := storage.NewAferoMemoryStorage()
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	return assetEnv{d: d, st: st, stor: stor}
}

func (e assetEnv) service(w audit.Writer) service.AssetService {
	return service.NewAssetService(e.st.Asset, e.st.Version, e.st.Tag, e.st.Field, e.stor, w, nil)
}

func newAssetSvcSpy(t *testing.T) (service.AssetService, assetEnv, *spyWriter) {
	t.Helper()
	spy := newSpy()
	env := newAssetEnv(t)
	return env.service(spy), env, spy
}

func newAssetSvc(t *testing.T) (service.AssetService, assetEnv) {
	t.Helper()
	env := newAssetEnv(t)
	return env.service(audit.NopWriter{}), env
}

// --- Get ---

func TestAssetService_Get_NotFound(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	_, err := svc.Get(context.Background(), "ws_1", "nonexistent")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestAssetService_Get_WrongWorkspace(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "ast_1", WorkspaceID: "ws_A"})
	_, err := svc.Get(context.Background(), "ws_B", "ast_1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong workspace, got %v", err)
	}
}

func TestAssetService_Get_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{
		ID:               "ast_1",
		WorkspaceID:      "ws_1",
		OriginalFilename: "hero.jpg",
		MimeType:         "image/jpeg",
	})
	dto, err := svc.Get(context.Background(), "ws_1", "ast_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.OriginalFilename != "hero.jpg" {
		t.Errorf("OriginalFilename: got %q, want %q", dto.OriginalFilename, "hero.jpg")
	}
	if dto.WorkspaceID != "ws_1" {
		t.Errorf("WorkspaceID: got %q, want %q", dto.WorkspaceID, "ws_1")
	}
	if dto.MimeType != "image/jpeg" {
		t.Errorf("MimeType: got %q, want %q", dto.MimeType, "image/jpeg")
	}
}

// --- List ---

func TestAssetService_List_Empty(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	out, err := svc.List(context.Background(), service.ListAssetsParams{WorkspaceID: "ws_1", Limit: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected empty list, got %d items", len(out))
	}
}

func TestAssetService_List_WorkspaceIsolation(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_A", OriginalFilename: "a.jpg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_B", OriginalFilename: "b.jpg"})
	out, err := svc.List(context.Background(), service.ListAssetsParams{WorkspaceID: "ws_A", Limit: 50})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 {
		t.Fatalf("expected 1 asset for ws_A, got %d", len(out))
	}
	if out[0].ID != "a1" {
		t.Errorf("unexpected asset ID: %q", out[0].ID)
	}
}

func TestAssetService_List_SimilarToIDsRestrictsResults(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	folderID := "folder_1"
	otherFolderID := "folder_2"
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", FolderID: &folderID, OriginalFilename: "a.jpg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", FolderID: &folderID, OriginalFilename: "b.jpg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a3", WorkspaceID: "ws_1", FolderID: &otherFolderID, OriginalFilename: "c.jpg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a4", WorkspaceID: "ws_1", FolderID: &folderID, OriginalFilename: "d.jpg"})

	out, err := svc.List(context.Background(), service.ListAssetsParams{
		WorkspaceID:  "ws_1",
		FolderID:     &folderID,
		SimilarToIDs: []string{"a1", "a3"},
		Limit:        50,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 1 || out[0].ID != "a1" {
		t.Fatalf("expected only a1 after allowlist and folder intersection, got %#v", out)
	}
}

func TestAssetService_List_SimilarToIDsEmptyReturnsNoRows(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg"})

	out, err := svc.List(context.Background(), service.ListAssetsParams{
		WorkspaceID:  "ws_1",
		SimilarToIDs: []string{},
		Limit:        50,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("expected empty allowlist to return no rows, got %d", len(out))
	}
}

func TestAssetService_List_SimilarToIDsNilAppliesNoRestriction(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", OriginalFilename: "b.jpg"})

	out, err := svc.List(context.Background(), service.ListAssetsParams{
		WorkspaceID: "ws_1",
		Limit:       50,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 2 {
		t.Fatalf("expected nil allowlist to apply no restriction, got %d", len(out))
	}
}

// --- Rename ---

func TestAssetService_Rename_EmptyStem(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})
	_, err := svc.Rename(context.Background(), "ws_1", "a1", "   ")
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestAssetService_Rename_NotFound(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	_, err := svc.Rename(context.Background(), "ws_1", "nope", "newname")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestAssetService_Rename_PreservesExtension(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})
	dto, err := svc.Rename(context.Background(), "ws_1", "a1", "banner")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.OriginalFilename != "banner.jpg" {
		t.Errorf("OriginalFilename: got %q, want %q", dto.OriginalFilename, "banner.jpg")
	}
}

func TestAssetService_Rename_NoOp(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})
	dto, err := svc.Rename(context.Background(), "ws_1", "a1", "photo")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.OriginalFilename != "photo.jpg" {
		t.Errorf("no-op rename should keep original filename, got %q", dto.OriginalFilename)
	}
}

// --- Move ---

func TestAssetService_Move_NotFound(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	folderID := "f1"
	_, err := svc.Move(context.Background(), "ws_1", "nope", service.MoveAssetParams{FolderID: &folderID})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestAssetService_Move_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "doc.pdf"})
	folderID := "folder_42"
	dto, err := svc.Move(context.Background(), "ws_1", "a1", service.MoveAssetParams{FolderID: &folderID})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.FolderID == nil || *dto.FolderID != "folder_42" {
		t.Errorf("FolderID: got %v, want %q", dto.FolderID, "folder_42")
	}
}

// --- Delete ---

// Delete is a plain DELETE scoped to the workspace: deleting an asset that
// does not exist succeeds. (The in-memory fake returned ErrNotFound.)
func TestAssetService_Delete_MissingIsNoOp(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	if err := svc.Delete(context.Background(), "ws_1", "nope"); err != nil {
		t.Fatalf("expected idempotent delete, got %v", err)
	}
}

func TestAssetService_Delete_OtherWorkspaceUntouched(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_A"})
	if err := svc.Delete(context.Background(), "ws_1", "a1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := svc.Get(context.Background(), "ws_A", "a1"); err != nil {
		t.Fatalf("asset in another workspace must survive: %v", err)
	}
}

func TestAssetService_Delete_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "old.png"})
	if err := svc.Delete(context.Background(), "ws_1", "a1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := svc.Get(context.Background(), "ws_1", "a1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestAssetService_Delete_ConflictProjectCover(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "cover.jpg"})
	if _, err := env.d.Writer.ExecContext(context.Background(),
		`UPDATE projects SET cover_asset_id = 'a1' WHERE id = 'proj_1'`); err != nil {
		t.Fatalf("set project cover: %v", err)
	}

	err := svc.Delete(context.Background(), "ws_1", "a1")
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("expected ErrConflict when asset is project cover, got %v", err)
	}
}

func TestAssetService_Delete_ConflictWorkspaceIcon(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "icon.png"})
	if _, err := env.d.Writer.ExecContext(context.Background(),
		`UPDATE workspaces SET icon_asset_id = 'a1' WHERE id = 'ws_1'`); err != nil {
		t.Fatalf("set workspace icon: %v", err)
	}

	err := svc.Delete(context.Background(), "ws_1", "a1")
	if !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("expected ErrConflict when asset is workspace icon, got %v", err)
	}
}

// IsProjectCover and IsWorkspaceIcon were stubbed to false in the in-memory
// fake; check them against the real queries, including workspace scoping.
func TestAssetRepository_IsProjectCoverAndWorkspaceIcon(t *testing.T) {
	t.Parallel()
	env := newAssetEnv(t)
	ctx := context.Background()
	fx.Asset(t, env.d, fx.AssetOpts{ID: "cover", WorkspaceID: "ws_1"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "icon", WorkspaceID: "ws_1"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "plain", WorkspaceID: "ws_1"})
	for _, q := range []string{
		`UPDATE projects SET cover_asset_id = 'cover' WHERE id = 'proj_1'`,
		`UPDATE workspaces SET icon_asset_id = 'icon' WHERE id = 'ws_1'`,
	} {
		if _, err := env.d.Writer.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, tc := range []struct {
		ws, asset         string
		wantCover, wantIc bool
	}{
		{"ws_1", "cover", true, false},
		{"ws_1", "icon", false, true},
		{"ws_1", "plain", false, false},
		{"ws_other", "cover", false, false},
		{"ws_other", "icon", false, false},
	} {
		cover, err := env.st.Asset.IsProjectCover(ctx, tc.ws, tc.asset)
		if err != nil {
			t.Fatalf("IsProjectCover(%s,%s): %v", tc.ws, tc.asset, err)
		}
		icon, err := env.st.Asset.IsWorkspaceIcon(ctx, tc.ws, tc.asset)
		if err != nil {
			t.Fatalf("IsWorkspaceIcon(%s,%s): %v", tc.ws, tc.asset, err)
		}
		if cover != tc.wantCover || icon != tc.wantIc {
			t.Errorf("%s/%s: cover=%v icon=%v, want cover=%v icon=%v",
				tc.ws, tc.asset, cover, icon, tc.wantCover, tc.wantIc)
		}
	}
}

// --- Audit events ---

func TestAssetService_Rename_EmitsAuditEvent(t *testing.T) {
	t.Parallel()
	svc, env, spy := newAssetSvcSpy(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})
	if _, err := svc.Rename(context.Background(), "ws_1", "a1", "banner"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastAsset()
	if e.EventType != audit.EventAssetRenamed {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventAssetRenamed)
	}
	if e.AssetID != "a1" {
		t.Errorf("AssetID: got %q, want %q", e.AssetID, "a1")
	}
	if e.WorkspaceID != "ws_1" {
		t.Errorf("WorkspaceID: got %q, want %q", e.WorkspaceID, "ws_1")
	}
}

func TestAssetService_Rename_NoAuditOnNoOp(t *testing.T) {
	t.Parallel()
	svc, env, spy := newAssetSvcSpy(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "photo.jpg"})
	if _, err := svc.Rename(context.Background(), "ws_1", "a1", "photo"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if spy.assetCount() != 0 {
		t.Errorf("expected no audit event on no-op rename, got %d", spy.assetCount())
	}
}

func TestAssetService_Move_EmitsAuditEvent(t *testing.T) {
	t.Parallel()
	svc, env, spy := newAssetSvcSpy(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "doc.pdf"})
	folderID := "folder_42"
	if _, err := svc.Move(
		context.Background(),
		"ws_1",
		"a1",
		service.MoveAssetParams{FolderID: &folderID},
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastAsset()
	if e.EventType != audit.EventAssetMoved {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventAssetMoved)
	}
	if e.AssetID != "a1" {
		t.Errorf("AssetID: got %q, want %q", e.AssetID, "a1")
	}
}

func TestAssetService_HardDelete_EmitsAuditEvent(t *testing.T) {
	t.Parallel()
	svc, env, spy := newAssetSvcSpy(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "old.png"})
	if err := svc.HardDelete(context.Background(), "ws_1", "a1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastAsset()
	if e.EventType != audit.EventAssetDeleted {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventAssetDeleted)
	}
	if e.AssetID != "a1" {
		t.Errorf("AssetID: got %q, want %q", e.AssetID, "a1")
	}
}

// hookWriter wraps spyWriter and fires OnWriteAsset before recording the event,
// allowing tests to assert repository state at the moment the audit write occurs.
type hookWriter struct {
	spyWriter

	OnWriteAsset func(audit.AssetEvent)
}

func (h *hookWriter) WriteAsset(ctx context.Context, e audit.AssetEvent) {
	if h.OnWriteAsset != nil {
		h.OnWriteAsset(e)
	}
	h.spyWriter.WriteAsset(ctx, e)
}

// TestAssetService_HardDelete_AuditBeforeDelete verifies that the audit event is
// written before the asset row is removed, preventing a FK constraint failure in
// the real DB (asset_events.asset_id REFERENCES assets.id).
func TestAssetService_HardDelete_AuditBeforeDelete(t *testing.T) {
	t.Parallel()
	env := newAssetEnv(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1"})

	hw := &hookWriter{}
	hw.OnWriteAsset = func(_ audit.AssetEvent) {
		if _, err := env.st.Asset.GetByID(context.Background(), "ws_1", "a1"); err != nil {
			t.Errorf("audit event fired after asset was deleted: %v", err)
		}
	}

	svc := env.service(hw)
	if err := svc.HardDelete(context.Background(), "ws_1", "a1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if hw.assetCount() == 0 {
		t.Error("expected audit event to be emitted")
	}
}

// --- BulkHardDelete ---

func TestAssetService_BulkHardDelete_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", OriginalFilename: "b.jpg", MimeType: "image/jpeg"})

	err := svc.BulkHardDelete(context.Background(), "ws_1", []string{"a1", "a2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err = svc.Get(context.Background(), "ws_1", "a1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("expected a1 to be deleted, got %v", err)
	}
}

func TestAssetService_BulkHardDelete_EmptyList(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	// No assets to delete — should be a no-op
	err := svc.BulkHardDelete(context.Background(), "ws_1", []string{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- BulkSetTag ---

func TestAssetService_BulkSetTag_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", OriginalFilename: "b.jpg", MimeType: "image/jpeg"})

	err := svc.BulkSetTag(context.Background(), "ws_1", "hero", []string{"a1", "a2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestAssetService_BulkSetTag_SkipsWrongWorkspace(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(
		t,
		env.d,
		fx.AssetOpts{ID: "a1", WorkspaceID: "ws_other", OriginalFilename: "a.jpg", MimeType: "image/jpeg"},
	)

	err := svc.BulkSetTag(context.Background(), "ws_1", "hero", []string{"a1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- BulkRemoveTag ---

func TestAssetService_BulkRemoveTag_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})

	// No error even if tag doesn't exist on asset
	err := svc.BulkRemoveTag(context.Background(), "ws_1", "hero", []string{"a1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- BulkMoveProject ---

func TestAssetService_BulkMoveProject_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", OriginalFilename: "b.jpg", MimeType: "image/jpeg"})
	projectID := "proj_1"

	err := svc.BulkMoveProject(context.Background(), "ws_1", []string{"a1", "a2"}, &projectID)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	dto, _ := svc.Get(context.Background(), "ws_1", "a1")
	if dto.ProjectID == nil || *dto.ProjectID != "proj_1" {
		t.Errorf("ProjectID: got %v, want proj_1", dto.ProjectID)
	}
}

func TestAssetService_BulkMoveProject_ClearProject(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	proj := "proj_1"
	fx.Asset(t, env.d, fx.AssetOpts{
		ID:               "a1",
		WorkspaceID:      "ws_1",
		OriginalFilename: "a.jpg",
		MimeType:         "image/jpeg",
		ProjectID:        &proj,
	})

	err := svc.BulkMoveProject(context.Background(), "ws_1", []string{"a1"}, nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	dto, _ := svc.Get(context.Background(), "ws_1", "a1")
	if dto.ProjectID != nil {
		t.Errorf("expected ProjectID cleared, got %q", *dto.ProjectID)
	}
}

// --- GetComments ---

func TestAssetService_GetComments_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})

	comments, err := svc.GetComments(context.Background(), "ws_1", "a1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if comments == nil {
		t.Error("expected non-nil slice")
	}
}

// ListComments was stubbed to nil, nil in the in-memory fake.
func TestAssetService_GetComments_ReturnsShareComments(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	ctx := context.Background()
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1"})
	user := fx.User(t, env.d, fx.UserOpts{})
	if _, err := env.d.WQ.CreateShare(ctx, dbgen.CreateShareParams{
		ID: "shr_1", WorkspaceID: "ws_1", CreatedBy: user.ID, Label: "review",
		TargetType: "asset", TargetID: "a1", AllowComments: 1,
	}); err != nil {
		t.Fatalf("create share: %v", err)
	}
	email := "reviewer@example.com"
	for _, c := range []dbgen.CreateCommentParams{
		{ID: "c1", ShareID: "shr_1", AssetID: "a1", AuthorName: "Ann", AuthorEmail: &email, Body: "Love it"},
		{ID: "c2", ShareID: "shr_1", AssetID: "a2", AuthorName: "Bob", Body: "Other asset"},
	} {
		if _, err := env.d.WQ.CreateComment(ctx, c); err != nil {
			t.Fatalf("create comment %s: %v", c.ID, err)
		}
	}

	comments, err := svc.GetComments(ctx, "ws_1", "a1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(comments) != 1 {
		t.Fatalf("expected 1 comment on a1, got %d: %+v", len(comments), comments)
	}
	got := comments[0]
	if got.ID != "c1" || got.AssetID != "a1" || got.ShareID != "shr_1" || got.AuthorName != "Ann" ||
		got.Body != "Love it" {
		t.Errorf("unexpected comment: %+v", got)
	}
	if got.AuthorEmail == nil || *got.AuthorEmail != email {
		t.Errorf("AuthorEmail: got %v, want %q", got.AuthorEmail, email)
	}
}

func TestAssetService_GetComments_NotFound(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	_, err := svc.GetComments(context.Background(), "ws_1", "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

// --- CountVersionsByAsset ---

func TestAssetService_CountVersionsByAsset_OK(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	n, err := svc.CountVersionsByAsset(context.Background(), "a1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n < 0 {
		t.Errorf("expected non-negative count, got %d", n)
	}
}

// --- CountVariantsByCurrentVersion ---

func TestAssetService_CountVariantsByCurrentVersion_OK(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	n, err := svc.CountVariantsByCurrentVersion(context.Background(), "a1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n < 0 {
		t.Errorf("expected non-negative count, got %d", n)
	}
}

// --- IsRebuildingVariants ---

func TestAssetService_IsRebuildingVariants_OK(t *testing.T) {
	t.Parallel()
	svc, _ := newAssetSvc(t)
	_, err := svc.IsRebuildingVariants(context.Background(), "ver_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// --- BatchVersionCounts ---

func TestAssetService_BatchVersionCounts_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1"})
	v1 := fx.Version(
		t,
		env.d,
		fx.VersionOpts{ID: "a1_v1", AssetID: "a1", WorkspaceID: "ws_1", VersionNum: 1, NotCurrent: true},
	)
	v2 := fx.Version(t, env.d, fx.VersionOpts{ID: "a1_v2", AssetID: "a1", WorkspaceID: "ws_1", VersionNum: 2})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v1.ID, WorkspaceID: "ws_1"})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v2.ID, WorkspaceID: "ws_1"})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v2.ID, WorkspaceID: "ws_1", Type: "image_crop"})

	result, err := svc.BatchVersionCounts(context.Background(), []string{"a1", "a2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := int64(2)
	if result["a1"] != want {
		t.Errorf("a1: got %d, want %d", result["a1"], want)
	}
	// Assets without rows are absent from the map (read as zero).
	if result["a2"] != 0 {
		t.Errorf("a2: got %d, want 0", result["a2"])
	}
}

// --- BatchVariantCounts ---

func TestAssetService_BatchVariantCounts_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1"})
	v1 := fx.Version(
		t,
		env.d,
		fx.VersionOpts{ID: "a1_v1", AssetID: "a1", WorkspaceID: "ws_1", VersionNum: 1, NotCurrent: true},
	)
	v2 := fx.Version(t, env.d, fx.VersionOpts{ID: "a1_v2", AssetID: "a1", WorkspaceID: "ws_1", VersionNum: 2})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v1.ID, WorkspaceID: "ws_1"})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v2.ID, WorkspaceID: "ws_1"})
	fx.Variant(t, env.d, fx.VariantOpts{VersionID: v2.ID, WorkspaceID: "ws_1", Type: "image_crop"})

	result, err := svc.BatchVariantCounts(context.Background(), []string{"a1", "a2"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// Only variants of the current version (a1_v2) count.
	want := int64(2)
	if result["a1"] != want {
		t.Errorf("a1: got %d, want %d", result["a1"], want)
	}
	// Assets without rows are absent from the map (read as zero).
	if result["a2"] != 0 {
		t.Errorf("a2: got %d, want 0", result["a2"])
	}
}

// --- CountByIDs ---

func TestAssetService_CountByIDs_OK(t *testing.T) {
	t.Parallel()
	svc, env := newAssetSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a1", WorkspaceID: "ws_1", OriginalFilename: "a.jpg", MimeType: "image/jpeg"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "a2", WorkspaceID: "ws_1", OriginalFilename: "b.jpg", MimeType: "image/jpeg"})
	n, err := svc.CountByIDs(context.Background(), "ws_1", []string{"a1", "a2", "a3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// a3 does not exist, so only a1 and a2 are counted.
	if n != 2 {
		t.Errorf("CountByIDs: got %d, want 2", n)
	}
}
