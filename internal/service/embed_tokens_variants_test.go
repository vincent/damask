package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/variantkey"
)

func TestEmbedVariants_ListAndResolve(t *testing.T) {
	ctx := context.Background()
	svc, env := newEmbedTokenSvc(t)
	seedEmbedAsset(t, env)

	currentVersion := embedTestAssetID + "_v1"
	params := `{"width":800,"format":"webp"}`
	// A non-current version of the same asset; its variants are never embedded.
	fx.Version(t, env.d, fx.VersionOpts{
		ID: "old_version", AssetID: embedTestAssetID, WorkspaceID: embedTestWorkspaceID,
		VersionNum: 2, NotCurrent: true,
	})
	// Explicit, distinct created_at values (created_at has one-second
	// resolution) keep the listing order of the variants deterministic.
	now := time.Now()
	mk := func(id, version, typ string, tp *string, key, status, hash string, at time.Time) {
		fx.Variant(t, env.d, fx.VariantOpts{
			ID: id, VersionID: version, WorkspaceID: embedTestWorkspaceID, Type: typ,
			TransformParams: tp, StorageKey: key, Status: status, ContentHash: hash, CreatedAt: at,
		})
	}
	mk("var_web", currentVersion, "image_resize", &params, "k/web.webp", "ready", "hash_web", now)
	mk("var_pending", currentVersion, "image_convert", nil, "k/pending.png", "processing", "", now)
	mk("var_old", "old_version", "image_crop", nil, "k/old.jpg", "ready", "", now)
	mk("var_manual_a", currentVersion, "manual", nil, "k/a.png", "ready", "", now.Add(time.Second))
	mk("var_manual_b", currentVersion, "manual", nil, "k/b.png", "ready", "", now.Add(2*time.Second))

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
