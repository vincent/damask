package service_test

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/apperr"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

// newTextTrackRepo returns the production text track repository over a fresh
// database holding the workspaces ws-1 and ws-2, each with an asset "asset-1"
// (asset IDs are global, so the second one is "asset-2").
func newTextTrackRepo(t *testing.T) *reposqlc.TextTrackRepo {
	t.Helper()
	d, st := stores.New(t)
	for _, id := range []string{"ws-1", "ws-2", "ws-a", "ws-b"} {
		fx.Workspace(t, d, fx.WorkspaceOpts{ID: id})
	}
	fx.Asset(t, d, fx.AssetOpts{ID: "asset-1", WorkspaceID: "ws-1"})
	return st.TextTrack
}

func newTextTrackSvc(t *testing.T) service.TextTrackService {
	t.Helper()
	return service.NewTextTrackService(newTextTrackRepo(t), nil, nil)
}

func TestTextTrackService_Create_Manual_OK(t *testing.T) {
	svc := newTextTrackSvc(t)
	dto, err := svc.Create(context.Background(), service.CreateTextTrackParams{
		WorkspaceID:    "ws-1",
		AssetID:        "asset-1",
		Source:         "manual",
		InitialContent: "hello world",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dto.Status != "ready" {
		t.Errorf("Status: got %q, want %q", dto.Status, "ready")
	}
	if dto.Content != "hello world" {
		t.Errorf("Content: got %q, want %q", dto.Content, "hello world")
	}
}

func TestTextTrackService_Create_EmptySource(t *testing.T) {
	svc := newTextTrackSvc(t)
	_, err := svc.Create(context.Background(), service.CreateTextTrackParams{
		WorkspaceID: "ws-1",
		AssetID:     "asset-1",
	})
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput, got %v", err)
	}
}

func TestTextTrackService_Get_NotFound(t *testing.T) {
	svc := newTextTrackSvc(t)
	_, err := svc.Get(context.Background(), "ws-1", "nope")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestTextTrackService_List_WorkspaceIsolation(t *testing.T) {
	svc := newTextTrackSvc(t)
	_, err := svc.Create(context.Background(), service.CreateTextTrackParams{
		WorkspaceID:    "ws-1",
		AssetID:        "asset-1",
		Source:         "manual",
		InitialContent: "hi",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	out, err := svc.List(context.Background(), "ws-2", "asset-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("expected 0 tracks for other workspace, got %d", len(out))
	}
}

func TestTextTrackService_Delete_OK(t *testing.T) {
	svc := newTextTrackSvc(t)
	dto, err := svc.Create(context.Background(), service.CreateTextTrackParams{
		WorkspaceID:    "ws-1",
		AssetID:        "asset-1",
		Source:         "manual",
		InitialContent: "hi",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if delErr := svc.Delete(context.Background(), "ws-1", dto.ID); delErr != nil {
		t.Fatalf("unexpected error: %v", delErr)
	}
	if _, getErr := svc.Get(context.Background(), "ws-1", dto.ID); !errors.Is(getErr, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", getErr)
	}
}

// -- Cross-workspace negative test --
// Reads of TextTrackRepository must return not-found for a different workspace
// ID than the one that owns the track, and writes must leave the track
// untouched. (The writes are scoped by `WHERE id = ? AND workspace_id = ?`, so
// they succeed as no-ops; the in-memory fake returned ErrNotFound instead.)

func TestTextTrackRepository_CrossWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	repo := newTextTrackRepo(t)

	wsA, wsB := "ws-a", "ws-b"
	track, err := repo.Create(ctx, repository.CreateTextTrackParams{
		ID: "track-1", WorkspaceID: wsA, AssetID: "asset-1", Source: "manual", Status: "ready",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if _, getErr := repo.Get(ctx, wsB, track.ID); !errors.Is(getErr, apperr.ErrNotFound) {
		t.Errorf("Get cross-workspace: expected ErrNotFound, got %v", getErr)
	}
	if out, listErr := repo.List(ctx, wsB, "asset-1"); listErr != nil || len(out) != 0 {
		t.Errorf("List cross-workspace: expected empty result, got %v, err=%v", out, listErr)
	}

	writes := []struct {
		name string
		run  func() error
	}{
		{"SetReady", func() error {
			return repo.SetReady(ctx, wsB, track.ID, repository.SetTextTrackReadyParams{Content: "x"})
		}},
		{"SetFailed", func() error { return repo.SetFailed(ctx, wsB, track.ID, "boom") }},
		{"Delete", func() error { return repo.Delete(ctx, wsB, track.ID) }},
	}
	for _, c := range writes {
		if writeErr := c.run(); writeErr != nil {
			t.Errorf("%s cross-workspace: unexpected error %v", c.name, writeErr)
		}
	}

	// The owner's track is exactly as created: still there, not failed, content untouched.
	got, getErr := repo.Get(ctx, wsA, track.ID)
	if getErr != nil {
		t.Fatalf("Get same-workspace after cross-workspace writes: %v", getErr)
	}
	if got.Status != "ready" || got.Content == "x" || (got.Error != nil && *got.Error != "") {
		t.Errorf("cross-workspace writes modified the track: %+v", got)
	}
}
