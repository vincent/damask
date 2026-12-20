package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"damask/server/internal/api"
	"damask/server/internal/apperr"
	"damask/server/internal/auth"
	"damask/server/internal/service"
	"damask/server/internal/testutil"
	"damask/server/internal/transform"
)

func sampleRecipeDTO() *service.RecipeDTO {
	now := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	return &service.RecipeDTO{
		ID:         "rcp_1",
		Name:       "Square",
		SourceKind: "video",
		Recipe: transform.Recipe{Version: 1, Steps: []transform.RecipeStep{
			{Op: "fit", Mode: "pad", Width: 720, Height: 720, Background: "#000000"},
			{Op: "encode", Format: "mp4"},
		}},
		CreatedAt: &now,
		UpdatedAt: &now,
	}
}

func TestListRecipes(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Recipes.ListFn = func(_ context.Context, workspaceID, kind string) ([]service.RecipeDTO, error) {
		if workspaceID != "ws_1" || kind != "video" {
			t.Fatalf("unexpected args ws=%s kind=%s", workspaceID, kind)
		}
		return []service.RecipeDTO{
			{ID: "builtin:tiktok", Name: "TikTok", SourceKind: "video", Builtin: true},
			*sampleRecipeDTO(),
		}, nil
	}
	req := testutil.BearerRequest(
		http.MethodGet,
		"/api/v1/recipes?source_kind=video",
		nil,
		env.MintToken(t, "usr_1", "ws_1"),
	)
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusOK)
	var body api.ListRecipesResponse
	testutil.DecodeJSON(t, resp, &body)
	if len(body.Recipes) != 2 || !body.Recipes[0].Builtin || body.Recipes[0].CreatedAt != "" {
		t.Fatalf("unexpected built-in entry: %+v", body.Recipes)
	}
	got := body.Recipes[1]
	if got.Recipe.Steps[0].Mode != "pad" || got.CreatedAt != "2026-12-20T10:00:00Z" {
		t.Fatalf("unexpected recipe entry: %+v", got)
	}
}

func TestGetRecipe_BuiltinIDWithColon(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Recipes.GetFn = func(_ context.Context, _, id string) (*service.RecipeDTO, error) {
		if id != "builtin:tiktok" {
			t.Fatalf("id = %q", id)
		}
		return &service.RecipeDTO{ID: id, Builtin: true}, nil
	}
	req := testutil.BearerRequest(
		http.MethodGet,
		"/api/v1/recipes/builtin:tiktok",
		nil,
		env.MintToken(t, "usr_1", "ws_1"),
	)
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusOK)
}

func TestCreateRecipe(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Recipes.CreateFn = func(_ context.Context, p service.CreateRecipeParams) (*service.RecipeDTO, error) {
		if p.WorkspaceID != "ws_1" || p.UserID != "usr_1" || p.SourceKind != "video" || len(p.Recipe) == 0 {
			t.Fatalf("unexpected params: %+v", p)
		}
		return sampleRecipeDTO(), nil
	}
	body := map[string]any{
		"name": "Square", "source_kind": "video",
		"recipe": map[string]any{"version": 1, "steps": []any{map[string]any{"op": "encode", "format": "mp4"}}},
	}
	req := testutil.BearerRequest(
		http.MethodPost,
		"/api/v1/recipes",
		testutil.JSONBody(body),
		env.MintToken(t, "usr_1", "ws_1"),
	)
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusCreated)
}

func TestCreateRecipe_RequestValidation(t *testing.T) {
	env := testutil.NewTestEnv(t)
	req := testutil.BearerRequest(http.MethodPost, "/api/v1/recipes",
		testutil.JSONBody(map[string]any{"name": " "}), env.MintToken(t, "usr_1", "ws_1"))
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusUnprocessableEntity)
	var body struct {
		Fields map[string]string `json:"fields"`
	}
	testutil.DecodeJSON(t, resp, &body)
	for _, f := range []string{"name", "source_kind", "recipe"} {
		if body.Fields[f] == "" {
			t.Errorf("expected field error for %s, got %v", f, body.Fields)
		}
	}
}

func TestRecipeWrites_ServiceErrorsMapToStatus(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
	}{
		{"conflict", apperr.ErrConflict, http.StatusConflict},
		{"forbidden", apperr.ErrForbidden, http.StatusForbidden},
		{"not found", apperr.ErrNotFound, http.StatusNotFound},
		{"invalid", apperr.ErrInvalidInput, http.StatusUnprocessableEntity},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			env := testutil.NewTestEnv(t)
			env.Recipes.UpdateFn = func(context.Context, service.UpdateRecipeParams) (*service.RecipeDTO, error) {
				return nil, tc.err
			}
			req := testutil.BearerRequest(http.MethodPut, "/api/v1/recipes/rcp_1",
				testutil.JSONBody(map[string]any{"name": "x"}), env.MintToken(t, "usr_1", "ws_1"))
			resp, err := env.App.Test(req)
			if err != nil {
				t.Fatal(err)
			}
			testutil.AssertStatus(t, resp, tc.status)
		})
	}
}

func TestRecipeWrites_ViewerForbidden(t *testing.T) {
	env := testutil.NewTestEnv(t)
	env.Workspace.GetMemberFn = func(_ context.Context, _, userID string) (*service.MemberDTO, error) {
		return &service.MemberDTO{UserID: userID, Role: string(auth.Viewer)}, nil
	}
	called := false
	env.Recipes.DeleteFn = func(context.Context, service.DeleteRecipeParams) error {
		called = true
		return nil
	}
	req := testutil.BearerRequest(http.MethodDelete, "/api/v1/recipes/rcp_1", nil, env.MintToken(t, "usr_1", "ws_1"))
	resp, err := env.App.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	testutil.AssertStatus(t, resp, http.StatusForbidden)
	if called {
		t.Fatal("viewer reached the service")
	}
}
