package service_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/db"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// watermarkEnv is the real database behind a watermark service, with
// workspace "ws-1" created.
type watermarkEnv struct {
	d  *db.DB
	st app.Stores
}

func newWatermarkSvc(t *testing.T) (service.WatermarkService, watermarkEnv) {
	t.Helper()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws-1"})
	return service.NewWatermarkService(st.Asset, st.Folder), watermarkEnv{d: d, st: st}
}

func TestWatermarkService_ResolveWatermarkAsset_FolderScope(t *testing.T) {
	svc, env := newWatermarkSvc(t)
	folder := fx.Folder(t, env.d, fx.FolderOpts{ID: "folder-1", WorkspaceID: "ws-1"})
	fx.Asset(t, env.d, fx.AssetOpts{
		ID: "asset-target", WorkspaceID: "ws-1", FolderID: &folder.ID, OriginalFilename: "photo.jpg",
	})
	fx.Asset(t, env.d, fx.AssetOpts{
		ID: "asset-wm", WorkspaceID: "ws-1", FolderID: &folder.ID,
		OriginalFilename: "my-watermark.png", StorageKey: "key/wm.png", MimeType: "image/png",
	})

	dto, err := svc.ResolveWatermarkAsset(context.Background(), "ws-1", "asset-target")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.ID != "asset-wm" || dto.Scope != "folder" {
		t.Errorf("expected asset-wm/folder, got %+v", dto)
	}
}

func TestWatermarkService_ResolveWatermarkAsset_FallsBackToWorkspace(t *testing.T) {
	svc, env := newWatermarkSvc(t)
	folder := fx.Folder(t, env.d, fx.FolderOpts{ID: "folder-1", WorkspaceID: "ws-1"})
	fx.Asset(t, env.d, fx.AssetOpts{
		ID: "asset-target", WorkspaceID: "ws-1", FolderID: &folder.ID, OriginalFilename: "photo.jpg",
	})
	fx.Asset(t, env.d, fx.AssetOpts{
		ID: "asset-wm", WorkspaceID: "ws-1",
		OriginalFilename: "WATERMARK.png", StorageKey: "key/wm.png", MimeType: "image/png",
	})

	dto, err := svc.ResolveWatermarkAsset(context.Background(), "ws-1", "asset-target")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.ID != "asset-wm" || dto.Scope != "workspace" {
		t.Errorf("expected asset-wm/workspace, got %+v", dto)
	}
}

func TestWatermarkService_ResolveWatermarkAsset_NoneFound(t *testing.T) {
	svc, env := newWatermarkSvc(t)
	fx.Asset(t, env.d, fx.AssetOpts{ID: "asset-target", WorkspaceID: "ws-1", OriginalFilename: "photo.jpg"})

	_, err := svc.ResolveWatermarkAsset(context.Background(), "ws-1", "asset-target")
	if !errors.Is(err, service.ErrNoWatermarkAsset) || !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrNoWatermarkAsset+ErrInvalidInput, got %v", err)
	}
}

// -- Cross-workspace negative test --
// AssetRepository's watermark finders must not leak assets across workspaces.

func TestAssetRepository_WatermarkCrossWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	d, st := stores.New(t)
	assets := st.Asset
	wsA := fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws-a"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws-b"})
	project := fx.Project(t, d, fx.ProjectOpts{ID: "project-1", WorkspaceID: wsA.ID})
	folder := fx.Folder(t, d, fx.FolderOpts{ID: "folder-1", WorkspaceID: wsA.ID, ProjectID: project.ID})
	folderID, projectID := folder.ID, project.ID
	fx.Asset(t, d, fx.AssetOpts{
		ID: "wm-1", WorkspaceID: wsA.ID, FolderID: &folderID, ProjectID: &projectID,
		OriginalFilename: "watermark.png",
	})

	if _, err := assets.FindWatermarkInFolder(ctx, "ws-b", folderID); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("FindWatermarkInFolder cross-workspace: expected ErrNotFound, got %v", err)
	}
	if _, err := assets.FindWatermarkInProject(ctx, "ws-b", projectID); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("FindWatermarkInProject cross-workspace: expected ErrNotFound, got %v", err)
	}
	if _, err := assets.FindWatermarkInWorkspace(ctx, "ws-b"); !errors.Is(err, apperr.ErrNotFound) {
		t.Errorf("FindWatermarkInWorkspace cross-workspace: expected ErrNotFound, got %v", err)
	}

	// Sanity: same-workspace access still works after all the negative checks above.
	if _, err := assets.FindWatermarkInWorkspace(ctx, "ws-a"); err != nil {
		t.Errorf("FindWatermarkInWorkspace same-workspace: unexpected error %v", err)
	}
}
