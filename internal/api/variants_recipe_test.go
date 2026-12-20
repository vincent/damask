//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"damask/server/internal/api"
	th "damask/server/internal/testhelpers"
)

func postRecipe(t *testing.T, env *th.TestEnv, path, assetID string, cookie *http.Cookie, recipe string) *http.Response {
	t.Helper()
	req := th.AuthRequest(http.MethodPost, "/api/v1/assets/"+assetID+path,
		th.JSONBody(api.CreateVariantRequest{Type: "recipe", Params: json.RawMessage(recipe)}), cookie)
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestCreateVariant_RecipeImageEndToEnd(t *testing.T) {
	env := th.SetupTestApp(t)
	assetID, cookie := createTestAsset(t, env) // 10x10 PNG
	env.JobServer.DrainForTest(context.Background())

	resp := postRecipe(t, env, "/variants", assetID, cookie,
		`{"version":1,"steps":[{"op":"fit","mode":"pad","width":40,"height":20,"background":"#00ff00"},{"op":"encode","format":"png"}]}`)
	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 202, got %d: %s", resp.StatusCode, body)
	}
	env.JobServer.DrainForTest(context.Background())

	var storageKey, params string
	row := env.Database.QueryRowContext(t.Context(),
		`SELECT storage_key, transform_params FROM variants WHERE type = 'recipe'`)
	if err := row.Scan(&storageKey, &params); err != nil {
		t.Fatalf("recipe variant not created: %v", err)
	}
	wantParams := `{"version":1,"steps":[{"op":"fit","mode":"pad","width":40,"height":20,"background":"#00ff00"},{"op":"encode","format":"png"}]}`
	if params != wantParams {
		t.Errorf("stored params = %s, want %s", params, wantParams)
	}

	rc, err := env.Storage.Get(t.Context(), storageKey)
	if err != nil {
		t.Fatalf("read variant file: %v", err)
	}
	defer rc.Close()
	cfg, err := png.DecodeConfig(rc)
	if err != nil {
		t.Fatalf("variant is not a PNG: %v", err)
	}
	if cfg.Width != 40 || cfg.Height != 20 {
		t.Fatalf("variant is %dx%d, want 40x20", cfg.Width, cfg.Height)
	}
}

func TestCreateVariant_RecipeInvalidReturns422(t *testing.T) {
	env := th.SetupTestApp(t)
	assetID, cookie := createTestAsset(t, env)

	resp := postRecipe(t, env, "/variants", assetID, cookie,
		`{"version":1,"steps":[{"op":"trim","duration":5},{"op":"encode","format":"png"}]}`)
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", resp.StatusCode)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	if msg, _ := body["error"].(string); msg != "invalid_recipe: steps[0].op: op_not_supported_for_output" {
		t.Fatalf("unexpected error message %q", msg)
	}
}

func TestGenerateDraft_RecipeValidatedAndCanonicalized(t *testing.T) {
	env := th.SetupTestApp(t)
	assetID, cookie := createTestAsset(t, env)
	env.JobServer.DrainForTest(context.Background())

	bad := postRecipe(t, env, "/variants/draft", assetID, cookie,
		`{"version":1,"steps":[{"op":"encode","format":"mp4"}]}`)
	if bad.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid recipe draft: expected 422, got %d", bad.StatusCode)
	}

	resp := postRecipe(t, env, "/variants/draft", assetID, cookie,
		`{"version":1,"steps":[{"op":"fit","width":5},{"op":"encode","format":"jpg"}]}`)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", resp.StatusCode)
	}
	var draft api.DraftGenerateResponse
	if err := json.NewDecoder(resp.Body).Decode(&draft); err != nil || draft.DraftKey == "" {
		t.Fatalf("decode draft response: %v", err)
	}
	env.JobServer.DrainForTest(context.Background())

	// Committing stores the canonical params the draft was generated from.
	commit := th.AuthRequest(http.MethodPost,
		"/api/v1/assets/"+assetID+"/variants/draft/"+draft.DraftKey+"/commit",
		th.JSONBody(map[string]string{}), cookie)
	commitResp, err := env.App.Test(commit)
	if err != nil {
		t.Fatal(err)
	}
	if commitResp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(commitResp.Body)
		t.Fatalf("commit: expected 201, got %d: %s", commitResp.StatusCode, body)
	}
	var params string
	if err := env.Database.QueryRowContext(t.Context(),
		`SELECT transform_params FROM variants WHERE type = 'recipe'`).Scan(&params); err != nil {
		t.Fatalf("committed variant not found: %v", err)
	}
	if !strings.Contains(params, `"format":"jpeg","quality":85`) {
		t.Fatalf("committed params not canonical: %s", params)
	}
}
