package service_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/audit"
	"damask/server/internal/db"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// projectEnv is the real database behind a project service, with the
// workspaces the tests below refer to by ID.
type projectEnv struct {
	d  *db.DB
	st app.Stores
}

func newProjectEnv(t *testing.T) projectEnv {
	t.Helper()
	d, st := stores.New(t)
	for _, id := range []string{"ws_1", "ws_2", "ws_A", "ws_B"} {
		fx.Workspace(t, d, fx.WorkspaceOpts{ID: id})
	}
	return projectEnv{d: d, st: st}
}

func newProjectSvc(t *testing.T) (service.ProjectService, projectEnv) {
	t.Helper()
	env := newProjectEnv(t)
	return service.NewProjectService(env.st.Project, audit.NopWriter{}), env
}

func newProjectSvcSpy(t *testing.T) (service.ProjectService, projectEnv, *spyWriter) {
	t.Helper()
	spy := newSpy()
	env := newProjectEnv(t)
	return service.NewProjectService(env.st.Project, spy), env, spy
}

// --- Create ---

func TestProjectService_Create_OK(t *testing.T) {
	svc, _ := newProjectSvc(t)
	dto, err := svc.Create(context.Background(), "ws_1", service.CreateProjectParams{Name: "Alpha"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Name != "Alpha" || dto.WorkspaceID != "ws_1" {
		t.Errorf("unexpected dto: %+v", dto)
	}
	if dto.ID == "" {
		t.Error("expected non-empty ID")
	}
}

func TestProjectService_Create_EmptyName(t *testing.T) {
	svc, _ := newProjectSvc(t)
	_, err := svc.Create(context.Background(), "ws_1", service.CreateProjectParams{Name: "   "})
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

// --- Get ---

func TestProjectService_Get_NotFound(t *testing.T) {
	svc, _ := newProjectSvc(t)
	_, err := svc.Get(context.Background(), "ws_1", "missing")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectService_Get_WrongWorkspace(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_A", Name: "X"})
	_, err := svc.Get(context.Background(), "ws_B", "p1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectService_Get_OK(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "Beta"})
	dto, err := svc.Get(context.Background(), "ws_1", "p1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Name != "Beta" {
		t.Errorf("Name: got %q, want %q", dto.Name, "Beta")
	}
}

// --- Update ---

func TestProjectService_Update_EmptyName(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "Gamma"})
	empty := ""
	_, err := svc.Update(context.Background(), "ws_1", "p1", service.UpdateProjectParams{Name: &empty})
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestProjectService_Update_NotFound(t *testing.T) {
	svc, _ := newProjectSvc(t)
	name := "X"
	_, err := svc.Update(context.Background(), "ws_1", "nope", service.UpdateProjectParams{Name: &name})
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectService_Update_OK(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "Old"})
	newName := "New"
	dto, err := svc.Update(context.Background(), "ws_1", "p1", service.UpdateProjectParams{Name: &newName})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Name != "New" {
		t.Errorf("Name: got %q, want %q", dto.Name, "New")
	}
}

// --- Delete ---

func TestProjectService_Delete_NotFound(t *testing.T) {
	svc, _ := newProjectSvc(t)
	err := svc.Delete(context.Background(), "ws_1", "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestProjectService_Delete_OK(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "ToDelete"})
	if err := svc.Delete(context.Background(), "ws_1", "p1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	_, err := svc.Get(context.Background(), "ws_1", "p1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestProjectService_Delete_UnlinksAssets(t *testing.T) {
	svc, env := newProjectSvc(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "ToDelete"})
	p1 := "p1"
	a := fx.Asset(t, env.d, fx.AssetOpts{WorkspaceID: "ws_1", ProjectID: &p1})

	if err := svc.Delete(context.Background(), "ws_1", "p1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got, err := env.st.Asset.GetByID(context.Background(), "ws_1", a.ID)
	if err != nil {
		t.Fatalf("asset should survive project deletion: %v", err)
	}
	if got.ProjectID != nil {
		t.Errorf("ProjectID: got %q, want nil (assets are unlinked, not deleted)", *got.ProjectID)
	}
}

func TestProjectService_Update_PreservesCoverAsset(t *testing.T) {
	svc, env := newProjectSvc(t)
	cover := fx.Asset(t, env.d, fx.AssetOpts{WorkspaceID: "ws_1"})
	coverID := cover.ID
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "Alpha"})
	if _, err := svc.Update(
		context.Background(),
		"ws_1",
		"p1",
		service.UpdateProjectParams{CoverAssetID: &coverID},
	); err != nil {
		t.Fatalf("set cover: %v", err)
	}

	newDesc := "updated desc"
	dto, err := svc.Update(context.Background(), "ws_1", "p1", service.UpdateProjectParams{Description: &newDesc})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.CoverAssetID == nil || *dto.CoverAssetID != coverID {
		t.Errorf("CoverAssetID: got %v, want %q (should be preserved on partial update)", dto.CoverAssetID, coverID)
	}
}

// IsProjectCover was stubbed to false in the in-memory fake.
func TestProjectService_CoverAsset_IsProjectCover(t *testing.T) {
	svc, env := newProjectSvc(t)
	cover := fx.Asset(t, env.d, fx.AssetOpts{WorkspaceID: "ws_1"})
	other := fx.Asset(t, env.d, fx.AssetOpts{WorkspaceID: "ws_1"})
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1"})
	ctx := context.Background()

	if _, err := svc.Update(ctx, "ws_1", "p1", service.UpdateProjectParams{CoverAssetID: &cover.ID}); err != nil {
		t.Fatalf("set cover: %v", err)
	}
	for _, tc := range []struct {
		name, ws, asset string
		want            bool
	}{
		{"cover asset", "ws_1", cover.ID, true},
		{"other asset", "ws_1", other.ID, false},
		{"cover asset, other workspace", "ws_2", cover.ID, false},
	} {
		got, err := env.st.Asset.IsProjectCover(ctx, tc.ws, tc.asset)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got != tc.want {
			t.Errorf("%s: IsProjectCover = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// --- Audit events ---

func TestProjectService_Create_EmitsAuditEvent(t *testing.T) {
	svc, _, spy := newProjectSvcSpy(t)
	if _, err := svc.Create(context.Background(), "ws_1", service.CreateProjectParams{Name: "Alpha"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastProject()
	if e.EventType != audit.EventProjectCreated {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventProjectCreated)
	}
	if e.WorkspaceID != "ws_1" {
		t.Errorf("WorkspaceID: got %q, want %q", e.WorkspaceID, "ws_1")
	}
}

func TestProjectService_Update_Rename_EmitsAuditEvent(t *testing.T) {
	svc, env, spy := newProjectSvcSpy(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "Old"})
	newName := "New"
	if _, err := svc.Update(
		context.Background(),
		"ws_1",
		"p1",
		service.UpdateProjectParams{Name: &newName},
	); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastProject()
	if e.EventType != audit.EventProjectRenamed {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventProjectRenamed)
	}
	if e.ProjectID != "p1" {
		t.Errorf("ProjectID: got %q, want %q", e.ProjectID, "p1")
	}
}

func TestProjectService_Delete_EmitsAuditEvent(t *testing.T) {
	svc, env, spy := newProjectSvcSpy(t)
	fx.Project(t, env.d, fx.ProjectOpts{ID: "p1", WorkspaceID: "ws_1", Name: "ToDelete"})
	if err := svc.Delete(context.Background(), "ws_1", "p1"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	e := spy.lastProject()
	if e.EventType != audit.EventProjectDeleted {
		t.Errorf("EventType: got %q, want %q", e.EventType, audit.EventProjectDeleted)
	}
	if e.ProjectID != "p1" {
		t.Errorf("ProjectID: got %q, want %q", e.ProjectID, "p1")
	}
}

// --- List ---

func TestProjectService_List_OK(t *testing.T) {
	t.Parallel()
	svc, _ := newProjectSvc(t)
	svc.Create(context.Background(), "ws_1", service.CreateProjectParams{Name: "Alpha"})
	svc.Create(context.Background(), "ws_1", service.CreateProjectParams{Name: "Beta"})
	svc.Create(context.Background(), "ws_2", service.CreateProjectParams{Name: "Gamma"})

	projects, err := svc.List(context.Background(), "ws_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(projects) != 2 {
		t.Errorf("expected 2 projects for ws_1, got %d", len(projects))
	}
}

func TestProjectService_List_Empty(t *testing.T) {
	t.Parallel()
	svc, _ := newProjectSvc(t)
	projects, err := svc.List(context.Background(), "ws_none")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(projects) != 0 {
		t.Errorf("expected empty list, got %d", len(projects))
	}
}
