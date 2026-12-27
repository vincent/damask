package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
	"damask/server/internal/testutil/mockservice"
	"damask/server/internal/workflow"

	"github.com/google/uuid"
)

// fakeJobQueue is a minimal queue.JobQueue recording the last enqueued job,
// used to assert EnqueueForWorkflow's payload without a real job runner.
type fakeJobQueue struct {
	lastWorkspaceID, lastJobType, lastPayload string
}

func (f *fakeJobQueue) Register(string, queue.HandlerFunc) {}

func (f *fakeJobQueue) Enqueue(_ context.Context, workspaceID, jobType, payload string) (dbgen.Job, error) {
	f.lastWorkspaceID = workspaceID
	f.lastJobType = jobType
	f.lastPayload = payload
	return dbgen.Job{ID: "job_1"}, nil
}

func (f *fakeJobQueue) Start(context.Context) {}
func (f *fakeJobQueue) Stop()                 {}

const autoTagTestWorkspaceID = "ws_1"

// newAutoTagEnv wires an AutoTagService against the production repositories
// on a fresh SQLite database (workspace "ws_1" exists), with tags stubbed by a mock.
func newAutoTagEnv(t *testing.T, tags service.TagService) (service.AutoTagService, *db.DB, app.Stores) {
	t.Helper()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: autoTagTestWorkspaceID, Name: "ws"})
	svc := service.NewAutoTagService(st.Asset, st.Workspace, st.AutoTagSug, nil, tags, nil)
	return svc, d, st
}

func seedAutoTagAsset(t *testing.T, d *db.DB, assetID string) {
	t.Helper()
	fx.Asset(t, d, fx.AssetOpts{ID: assetID, WorkspaceID: autoTagTestWorkspaceID})
}

//nolint:unparam // assetID kept general; every current test case happens to use the same asset.
func seedAutoTagSuggestion(t *testing.T, st app.Stores, assetID, tagName string) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := st.AutoTagSug.Create(t.Context(), repository.CreateAutoTagSuggestionParams{
		ID: id, WorkspaceID: autoTagTestWorkspaceID, AssetID: assetID, TagName: tagName,
	}); err != nil {
		t.Fatalf("seed suggestion: %v", err)
	}
	return id
}

func TestAutoTagService_AcceptSuggestion_AssetMismatch_ReturnsNotFound(t *testing.T) {
	svc, d, st := newAutoTagEnv(t, mockservice.NewTagService())
	seedAutoTagAsset(t, d, "ast_1")
	seedAutoTagAsset(t, d, "ast_2")
	sugID := seedAutoTagSuggestion(t, st, "ast_1", "hero")

	_, err := svc.AcceptSuggestion(context.Background(), autoTagTestWorkspaceID, "ast_2", sugID)
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for mismatched asset id, got %v", err)
	}
}

func TestAutoTagService_DismissSuggestion_AssetMismatch_ReturnsNotFound(t *testing.T) {
	svc, d, st := newAutoTagEnv(t, mockservice.NewTagService())
	seedAutoTagAsset(t, d, "ast_1")
	seedAutoTagAsset(t, d, "ast_2")
	sugID := seedAutoTagSuggestion(t, st, "ast_1", "hero")

	err := svc.DismissSuggestion(context.Background(), autoTagTestWorkspaceID, "ast_2", sugID)
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for mismatched asset id, got %v", err)
	}
}

func TestAutoTagService_EnqueueForWorkflow_InvalidMode(t *testing.T) {
	svc, d, _ := newAutoTagEnv(t, mockservice.NewTagService())
	seedAutoTagAsset(t, d, "ast_1")

	err := svc.EnqueueForWorkflow(context.Background(), autoTagTestWorkspaceID, "ast_1", "bogus", nil)
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bogus mode, got %v", err)
	}
}

func TestAutoTagService_EnqueueForWorkflow_NonTaggableMime(t *testing.T) {
	svc, d, _ := newAutoTagEnv(t, mockservice.NewTagService())
	fx.Asset(t, d, fx.AssetOpts{
		ID: "ast_zip", WorkspaceID: autoTagTestWorkspaceID,
		OriginalFilename: "archive.zip", MimeType: "application/zip",
	})

	err := svc.EnqueueForWorkflow(context.Background(), autoTagTestWorkspaceID, "ast_zip", "pending", nil)
	if !errors.Is(err, apperr.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for non-taggable mime, got %v", err)
	}
}

func TestAutoTagService_EnqueueForWorkflow_EnqueuesWithContinuation(t *testing.T) {
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: autoTagTestWorkspaceID, Name: "ws"})
	seedAutoTagAsset(t, d, "ast_1")

	q := &fakeJobQueue{}
	svc := service.NewAutoTagService(st.Asset, st.Workspace, st.AutoTagSug, q, mockservice.NewTagService(), nil)

	cont := &workflow.NodeContinuation{
		RunID: "run_1", NodeID: "n1", WorkflowID: "wf_1", WorkspaceID: autoTagTestWorkspaceID,
	}
	if err := svc.EnqueueForWorkflow(
		context.Background(), autoTagTestWorkspaceID, "ast_1", "silent", cont,
	); err != nil {
		t.Fatalf("EnqueueForWorkflow: %v", err)
	}

	if q.lastJobType != "auto_tag" {
		t.Errorf("expected job type auto_tag, got %q", q.lastJobType)
	}
	if q.lastWorkspaceID != autoTagTestWorkspaceID {
		t.Errorf("expected workspace %q, got %q", autoTagTestWorkspaceID, q.lastWorkspaceID)
	}

	var payload struct {
		Mode         string `json:"mode"`
		AssetID      string `json:"asset_id"`
		Continuation struct {
			RunID string `json:"run_id"`
		} `json:"continuation"`
	}
	if err := json.Unmarshal([]byte(q.lastPayload), &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	if payload.Mode != "silent" || payload.AssetID != "ast_1" {
		t.Errorf("unexpected payload: %+v", payload)
	}
	if payload.Continuation.RunID != "run_1" {
		t.Errorf("expected continuation to be embedded in payload, got %+v", payload)
	}
}

func TestAutoTagService_AcceptAll_ContinuesPastPerItemErrors(t *testing.T) {
	tags := mockservice.NewTagService()
	tags.AddToAssetFn = func(_ context.Context, _, _, tagName string) (*service.TagDTO, error) {
		if tagName == "bad-tag" {
			return nil, errors.New("boom")
		}
		return &service.TagDTO{Name: tagName}, nil
	}
	svc, d, st := newAutoTagEnv(t, tags)
	seedAutoTagAsset(t, d, "ast_1")
	seedAutoTagSuggestion(t, st, "ast_1", "ok-tag-1")
	seedAutoTagSuggestion(t, st, "ast_1", "bad-tag")
	seedAutoTagSuggestion(t, st, "ast_1", "ok-tag-2")

	accepted, err := svc.AcceptAll(context.Background(), autoTagTestWorkspaceID, "ast_1")
	if err != nil {
		t.Fatalf("expected partial success without error, got %v", err)
	}
	if accepted != 2 {
		t.Fatalf("expected 2 accepted, got %d", accepted)
	}

	remaining, err := st.AutoTagSug.List(context.Background(), autoTagTestWorkspaceID, "ast_1")
	if err != nil {
		t.Fatalf("list remaining: %v", err)
	}
	if len(remaining) != 1 || remaining[0].TagName != "bad-tag" {
		t.Fatalf("expected only bad-tag to remain, got %+v", remaining)
	}
}

func TestAutoTagService_AcceptAll_AllFail_ReturnsError(t *testing.T) {
	tags := mockservice.NewTagService()
	tags.AddToAssetFn = func(_ context.Context, _, _, _ string) (*service.TagDTO, error) {
		return nil, errors.New("boom")
	}
	svc, d, st := newAutoTagEnv(t, tags)
	seedAutoTagAsset(t, d, "ast_1")
	seedAutoTagSuggestion(t, st, "ast_1", "bad-tag-1")
	seedAutoTagSuggestion(t, st, "ast_1", "bad-tag-2")

	accepted, err := svc.AcceptAll(context.Background(), autoTagTestWorkspaceID, "ast_1")
	if err == nil {
		t.Fatal("expected error when every suggestion fails")
	}
	if accepted != 0 {
		t.Fatalf("expected 0 accepted, got %d", accepted)
	}
}

// -- Cross-workspace negative test --
// AutoTagSuggestionRepository must not leak suggestions across workspaces.

func TestAutoTagSuggestionRepository_CrossWorkspaceIsolation(t *testing.T) {
	ctx := context.Background()
	d, st := stores.New(t)
	repo := st.AutoTagSug

	wsA, wsB := "ws-a", "ws-b"
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: wsA})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: wsB})
	fx.Asset(t, d, fx.AssetOpts{ID: "asset-1", WorkspaceID: wsA})
	sug, err := repo.Create(ctx, repository.CreateAutoTagSuggestionParams{
		ID: "sug-1", WorkspaceID: wsA, AssetID: "asset-1", TagName: "hero",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	if out, listErr := repo.List(ctx, wsB, "asset-1"); listErr != nil || len(out) != 0 {
		t.Errorf("List cross-workspace: expected empty, got %v, err=%v", out, listErr)
	}
	if _, getErr := repo.Get(ctx, wsB, sug.ID); !errors.Is(getErr, apperr.ErrNotFound) {
		t.Errorf("Get cross-workspace: expected ErrNotFound, got %v", getErr)
	}
	// The real Delete is a workspace-scoped no-op (callers Get first, which
	// is what reports not-found); it must not remove another workspace's row.
	if delErr := repo.Delete(ctx, wsB, sug.ID); delErr != nil {
		t.Errorf("Delete cross-workspace: unexpected error %v", delErr)
	}
	if delByAssetErr := repo.DeleteByAsset(ctx, wsB, "asset-1"); delByAssetErr != nil {
		t.Errorf("DeleteByAsset cross-workspace: unexpected error %v", delByAssetErr)
	}
	// Sanity: neither cross-workspace delete may have removed it.
	if _, getErr := repo.Get(ctx, wsA, sug.ID); getErr != nil {
		t.Errorf("Get same-workspace after cross-workspace deletes: unexpected error %v", getErr)
	}
}

// Suggestions reference assets with ON DELETE CASCADE: removing the asset must
// remove its pending suggestions.
func TestAutoTagSuggestionRepository_CascadesWithAsset(t *testing.T) {
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: autoTagTestWorkspaceID})
	seedAutoTagAsset(t, d, "ast_1")
	sugID := seedAutoTagSuggestion(t, st, "ast_1", "hero")

	if _, err := d.Writer.ExecContext(t.Context(), `DELETE FROM assets WHERE id = ?`, "ast_1"); err != nil {
		t.Fatalf("delete asset: %v", err)
	}
	if _, err := st.AutoTagSug.Get(t.Context(), autoTagTestWorkspaceID, sugID); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("Get after asset delete: got %v, want ErrNotFound", err)
	}
}
