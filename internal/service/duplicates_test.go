package service_test

import (
	"context"
	"strings"
	"testing"

	"damask/server/internal/app"
	"damask/server/internal/db"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
)

const dupTestWorkspaceID = "ws_dup"

// dupEnv is the real database behind a duplicate service, with workspace
// dupTestWorkspaceID (duplicate detection "warn") created.
type dupEnv struct {
	d    *db.DB
	st   app.Stores
	stor storage.Storage
}

func newDuplicateEnv(t *testing.T) (service.DuplicateService, dupEnv) {
	t.Helper()
	d, st := stores.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: dupTestWorkspaceID, DuplicateDetectionMode: "warn"})
	stor, err := storage.NewAferoMemoryStorage()
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	svc := service.NewDuplicateService(st.Version, st.Asset, st.Workspace, stor)
	return svc, dupEnv{d: d, st: st, stor: stor}
}

func seedDupAsset(t *testing.T, env dupEnv, assetID, filename string) {
	t.Helper()
	fx.Asset(t, env.d, fx.AssetOpts{
		ID: assetID, WorkspaceID: dupTestWorkspaceID,
		OriginalFilename: filename, StorageKey: "k/" + assetID,
	})
}

// seedDupVersion adds a version of an asset created with seedDupAsset.
func seedDupVersion(t *testing.T, env dupEnv, o fx.VersionOpts) {
	t.Helper()
	if o.WorkspaceID == "" {
		o.WorkspaceID = dupTestWorkspaceID
	}
	fx.Version(t, env.d, o)
}

func TestDuplicateService_FindDuplicate_NoMatch(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	seedDupAsset(t, env, "ast_1", "a.jpg")
	seedDupVersion(t, env, fx.VersionOpts{ID: "v1", AssetID: "ast_1", ContentHash: "hash-a", StorageKey: "k/ast_1"})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-b", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup != nil {
		t.Fatalf("expected no match, got %+v", dup)
	}
}

func TestDuplicateService_FindDuplicate_MatchesOtherAsset(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	stor := env.stor
	seedDupAsset(t, env, "ast_1", "existing.jpg")
	seedDupVersion(t, env, fx.VersionOpts{ID: "v1", AssetID: "ast_1", ContentHash: "hash-a", StorageKey: "k/ast_1"})
	if err := stor.Put(context.Background(), "k/ast_1", strings.NewReader("bytes")); err != nil {
		t.Fatalf("seed storage: %v", err)
	}

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup == nil {
		t.Fatal("expected a match")
	}
	if dup.AssetID != "ast_1" || dup.OriginalFilename != "existing.jpg" {
		t.Errorf("got %+v", dup)
	}
	if !dup.StorageAvailable {
		t.Errorf("expected StorageAvailable=true when the storage key exists")
	}
}

func TestDuplicateService_FindDuplicate_ExcludesSelf(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	seedDupAsset(t, env, "ast_1", "a.jpg")
	seedDupVersion(t, env, fx.VersionOpts{ID: "v1", AssetID: "ast_1", ContentHash: "hash-a", StorageKey: "k/ast_1"})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup != nil {
		t.Fatalf("expected self-match to be excluded, got %+v", dup)
	}
}

func TestDuplicateService_FindDuplicate_PrefersLiveOverDeleted(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	seedDupAsset(t, env, "ast_deleted", "deleted.jpg")
	seedDupAsset(t, env, "ast_live", "live.jpg")
	seedDupVersion(t, env, fx.VersionOpts{
		ID: "v_deleted", AssetID: "ast_deleted", ContentHash: "hash-a", StorageKey: "k/ast_deleted",
		NotCurrent: true, Deleted: true,
	})
	seedDupVersion(t, env, fx.VersionOpts{
		ID: "v_live", AssetID: "ast_live", ContentHash: "hash-a", StorageKey: "k/ast_live",
	})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup == nil || dup.AssetID != "ast_live" {
		t.Fatalf("expected live version to win, got %+v", dup)
	}
	if dup.IsDeletedVersion {
		t.Errorf("expected IsDeletedVersion=false for the live match")
	}
}

func TestDuplicateService_FindDuplicate_MatchesSoftDeletedOnly(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	seedDupAsset(t, env, "ast_deleted", "deleted.jpg")
	seedDupVersion(t, env, fx.VersionOpts{
		ID: "v_deleted", AssetID: "ast_deleted", ContentHash: "hash-a", StorageKey: "k/ast_deleted",
		NotCurrent: true, Deleted: true,
	})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup == nil {
		t.Fatal("expected a match against the soft-deleted version")
	}
	if !dup.IsDeletedVersion {
		t.Errorf("expected IsDeletedVersion=true")
	}
}

func TestDuplicateService_FindDuplicate_StorageUnavailable(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	seedDupAsset(t, env, "ast_1", "a.jpg")
	seedDupVersion(t, env, fx.VersionOpts{
		ID: "v1", AssetID: "ast_1", ContentHash: "hash-a", StorageKey: "k/does-not-exist-in-storage",
	})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup == nil {
		t.Fatal("expected a match")
	}
	if dup.StorageAvailable {
		t.Errorf("expected StorageAvailable=false for a storage key never written")
	}
}

func TestDuplicateService_FindDuplicate_ScopedToWorkspace(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	other := fx.Workspace(t, env.d, fx.WorkspaceOpts{ID: "ws_other"})
	fx.Asset(t, env.d, fx.AssetOpts{ID: "ast_other_ws", WorkspaceID: other.ID, OriginalFilename: "a.jpg"})
	fx.Version(t, env.d, fx.VersionOpts{
		ID: "v1", AssetID: "ast_other_ws", WorkspaceID: other.ID, ContentHash: "hash-a", StorageKey: "k/ast_other_ws",
	})

	dup, err := svc.FindDuplicate(context.Background(), dupTestWorkspaceID, "hash-a", "ast_new")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dup != nil {
		t.Fatalf("expected no cross-workspace match, got %+v", dup)
	}
}

func TestDuplicateService_Mode_DefaultsToWarn(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	// No explicit mode: the column default applies.
	fx.Workspace(t, env.d, fx.WorkspaceOpts{ID: "ws_empty_mode"})

	mode, err := svc.Mode(context.Background(), "ws_empty_mode")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mode != service.DuplicateModeWarn {
		t.Errorf("got %q, want warn", mode)
	}
}

func TestDuplicateService_Mode_Off(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	fx.Workspace(t, env.d, fx.WorkspaceOpts{ID: "ws_off", DuplicateDetectionMode: "off"})

	mode, err := svc.Mode(context.Background(), "ws_off")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mode != service.DuplicateModeOff {
		t.Errorf("got %q, want off", mode)
	}
}

func TestDuplicateService_Mode_Block(t *testing.T) {
	svc, env := newDuplicateEnv(t)
	fx.Workspace(t, env.d, fx.WorkspaceOpts{ID: "ws_block", DuplicateDetectionMode: "block"})

	mode, err := svc.Mode(context.Background(), "ws_block")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mode != service.DuplicateModeBlock {
		t.Errorf("got %q, want block", mode)
	}
}
