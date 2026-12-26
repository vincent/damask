package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/repository"
	"damask/server/internal/repository/memory"
	"damask/server/internal/service"
	"damask/server/internal/variantkey"
)

func TestEmbedVariants_ListAndResolve(t *testing.T) {
	ctx := context.Background()
	tokens := memory.NewEmbedTokenRepo()
	assets := memory.NewAssetRepo()
	versions := memory.NewRealVersionRepo()
	variants := memory.NewRealVariantRepo()
	svc := service.NewEmbedTokenService(tokens, assets, versions, variants, embedTestBaseURL)
	seedEmbedAsset(assets, versions)

	currentVersion := embedTestAssetID + "_v1"
	params := `{"width":800,"format":"webp"}`
	now := time.Now()
	variants.Seed(
		repository.Variant{
			ID: "var_web", WorkspaceID: embedTestWorkspaceID, AssetVersionID: currentVersion,
			Type: "image_resize", TransformParams: &params, StorageKey: "k/web.webp",
			Status: "ready", ContentHash: "hash_web", CreatedAt: now,
		},
		repository.Variant{
			ID: "var_pending", WorkspaceID: embedTestWorkspaceID, AssetVersionID: currentVersion,
			Type: "image_convert", StorageKey: "k/pending.png", Status: "processing", CreatedAt: now,
		},
		repository.Variant{
			ID: "var_old", WorkspaceID: embedTestWorkspaceID, AssetVersionID: "old_version",
			Type: "image_crop", StorageKey: "k/old.jpg", Status: "ready", CreatedAt: now,
		},
		repository.Variant{
			ID: "var_manual_a", WorkspaceID: embedTestWorkspaceID, AssetVersionID: currentVersion,
			Type: "manual", StorageKey: "k/a.png", Status: "ready", CreatedAt: now.Add(time.Second),
		},
		repository.Variant{
			ID: "var_manual_b", WorkspaceID: embedTestWorkspaceID, AssetVersionID: currentVersion,
			Type: "manual", StorageKey: "k/b.png", Status: "ready", CreatedAt: now.Add(2 * time.Second),
		},
	)

	dto, err := svc.GetOrCreate(ctx, embedTestWorkspaceID, embedTestAssetID, "usr_1")
	if err != nil {
		t.Fatalf("GetOrCreate: %v", err)
	}
	webKey := variantkey.Key("image_resize", &params)
	gotKeys := map[string]string{}
	for _, v := range dto.Variants {
		gotKeys[v.Key] = v.URL
		if !strings.HasPrefix(v.URL, dto.PublicURL+"/variants/") {
			t.Errorf("variant url %q is not under %q", v.URL, dto.PublicURL)
		}
	}
	// Ready variants of the current version only; manual uploads are never
	// rebuilt, so they are always addressed by their own id.
	wantKeys := []string{webKey, "var_manual_a", "var_manual_b"}
	if len(gotKeys) != len(wantKeys) {
		t.Fatalf("variant keys = %v, want %v", gotKeys, wantKeys)
	}
	for _, k := range wantKeys {
		if _, ok := gotKeys[k]; !ok {
			t.Errorf("missing variant key %q in %v", k, gotKeys)
		}
	}

	tests := []struct {
		name        string
		key         string
		wantStorage string
		wantErr     error
	}{
		{"by stable key", webKey, "k/web.webp", nil},
		{"by variant id", "var_web", "k/web.webp", nil},
		{"manual by id", "var_manual_a", "k/a.png", nil},
		{"second manual by id", "var_manual_b", "k/b.png", nil},
		{"manual by definition key", variantkey.Key("manual", nil), "", apperr.ErrNotFound},
		{"not ready", "var_pending", "", apperr.ErrNotFound},
		{"old version", "var_old", "", apperr.ErrNotFound},
		{"unknown", "nope-12345678", "", apperr.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, resErr := svc.ResolveVariantFile(ctx, dto.ID, tt.key)
			if tt.wantErr != nil {
				if !errors.Is(resErr, tt.wantErr) {
					t.Fatalf("got %v, want %v", resErr, tt.wantErr)
				}
				return
			}
			if resErr != nil {
				t.Fatalf("resolve: %v", resErr)
			}
			if res.StorageKey != tt.wantStorage {
				t.Fatalf("storage key = %q, want %q", res.StorageKey, tt.wantStorage)
			}
			if res.ContentHash == "" {
				t.Error("expected a non-empty ETag source")
			}
		})
	}

	res, err := svc.ResolveVariantFile(ctx, dto.ID, webKey)
	if err != nil {
		t.Fatal(err)
	}
	if res.MimeType != "image/webp" || res.Filename != "photo-image_resize.webp" || res.ContentHash != "hash_web" {
		t.Errorf("unexpected resolved embed %+v", res)
	}

	if revErr := svc.Revoke(ctx, embedTestWorkspaceID, embedTestAssetID); revErr != nil {
		t.Fatal(revErr)
	}
	if _, goneErr := svc.ResolveVariantFile(ctx, dto.ID, webKey); !errors.Is(goneErr, service.ErrGone) {
		t.Fatalf("revoked: got %v, want ErrGone", goneErr)
	}
}
