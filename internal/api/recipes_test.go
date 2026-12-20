//go:build integration

package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"damask/server/internal/api"
	th "damask/server/internal/testhelpers"
)

func doJSON(t *testing.T, env *th.TestEnv, method, path string, body any, cookie *http.Cookie, out any) int {
	t.Helper()
	var reqBody io.Reader
	if body != nil {
		reqBody = th.JSONBody(body)
	}
	resp, err := env.App.Test(th.AuthRequest(method, path, reqBody, cookie))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode < 300 {
		if err = json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode %s %s: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func TestRecipes_CRUDAgainstSQLite(t *testing.T) {
	env := th.SetupTestApp(t)
	res := th.Register(t, env, "Recipe User", "recipes@test.com", "password123")
	c := res.Cookie

	var created api.RecipeResponse
	status := doJSON(t, env, http.MethodPost, "/api/v1/recipes", map[string]any{
		"name":        "Thumb",
		"description": "small webp",
		"source_kind": "image",
		"recipe": json.RawMessage(
			`{"version":1,"steps":[{"op":"fit","mode":"cover","width":32,"height":32},{"op":"encode","format":"png"}]}`,
		),
	}, c, &created)
	if status != http.StatusCreated || created.ID == "" || created.Builtin {
		t.Fatalf("create: status %d, %+v", status, created)
	}

	// The unique index is case-insensitive.
	status = doJSON(t, env, http.MethodPost, "/api/v1/recipes", map[string]any{
		"name": "THUMB", "source_kind": "image",
		"recipe": json.RawMessage(`{"version":1,"steps":[{"op":"encode","format":"png"}]}`),
	}, c, nil)
	if status != http.StatusConflict {
		t.Fatalf("duplicate name: expected 409, got %d", status)
	}

	var list api.ListRecipesResponse
	if status = doJSON(
		t,
		env,
		http.MethodGet,
		"/api/v1/recipes?source_kind=image",
		nil,
		c,
		&list,
	); status != http.StatusOK {
		t.Fatalf("list: %d", status)
	}
	if len(list.Recipes) != 1 || list.Recipes[0].ID != created.ID {
		t.Fatalf("image list = %+v", list.Recipes)
	}
	if status = doJSON(
		t,
		env,
		http.MethodGet,
		"/api/v1/recipes",
		nil,
		c,
		&list,
	); status != http.StatusOK || len(list.Recipes) < 2 ||
		!list.Recipes[0].Builtin {
		t.Fatalf("full list should start with built-ins: %d %+v", status, list.Recipes)
	}

	var updated api.RecipeResponse
	status = doJSON(
		t,
		env,
		http.MethodPut,
		"/api/v1/recipes/"+created.ID,
		map[string]any{"name": "Thumbnail"},
		c,
		&updated,
	)
	if status != http.StatusOK || updated.Name != "Thumbnail" || updated.Description != "small webp" {
		t.Fatalf("update: %d %+v", status, updated)
	}

	if status = doJSON(
		t,
		env,
		http.MethodPut,
		"/api/v1/recipes/builtin:tiktok",
		map[string]any{"name": "x"},
		c,
		nil,
	); status != http.StatusForbidden {
		t.Fatalf("update builtin: expected 403, got %d", status)
	}

	// A saved recipe is applied by sending its JSON as recipe variant params.
	assetID := uploadTestVariantAsset(t, env, "src.png", c)
	env.JobServer.DrainForTest(context.Background())
	params, _ := json.Marshal(updated.Recipe)
	status = doJSON(t, env, http.MethodPost, "/api/v1/assets/"+assetID+"/variants",
		api.CreateVariantRequest{Type: "recipe", Params: params}, c, nil)
	if status != http.StatusAccepted {
		t.Fatalf("create variant from recipe: %d", status)
	}
	env.JobServer.DrainForTest(context.Background())

	if status = doJSON(
		t,
		env,
		http.MethodDelete,
		"/api/v1/recipes/"+created.ID,
		nil,
		c,
		nil,
	); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	if status = doJSON(
		t,
		env,
		http.MethodGet,
		"/api/v1/recipes/"+created.ID,
		nil,
		c,
		nil,
	); status != http.StatusNotFound {
		t.Fatalf("get after delete: %d", status)
	}

	// Deleting the recipe leaves the variant (and its snapshot params) intact.
	var stored string
	if err := env.Database.QueryRowContext(t.Context(),
		`SELECT transform_params FROM variants WHERE type = 'recipe'`).Scan(&stored); err != nil {
		t.Fatalf("variant from recipe missing: %v", err)
	}
	if stored != string(params) {
		t.Fatalf("variant params = %s, want snapshot %s", stored, params)
	}
}
