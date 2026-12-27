package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"damask/server/internal/apperr"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/service"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/testdb/stores"
	"damask/server/internal/transform"
)

const (
	imageResizeRecipe = `{"version":1,"steps":[{"op":"fit","width":800},{"op":"encode","format":"webp"}]}`
	videoPadRecipe    = `{"version":1,"steps":[{"op":"fit","mode":"pad","width":720,"height":720},{"op":"encode","format":"mp4"}]}`
)

// newRecipeRepo returns the production recipe repository over a fresh
// database holding the workspaces ws_1 and ws_2 and the users usr_1..usr_3
// that the recipe tests refer to by ID.
func newRecipeRepo(t *testing.T) *reposqlc.RecipeRepo {
	t.Helper()
	d, st := stores.New(t)
	for _, id := range []string{"ws_1", "ws_2"} {
		fx.Workspace(t, d, fx.WorkspaceOpts{ID: id})
	}
	for _, id := range []string{"usr_1", "usr_2", "usr_3"} {
		fx.User(t, d, fx.UserOpts{ID: id})
	}
	return st.Recipe
}

func newRecipeSvc(t *testing.T) service.RecipeService {
	t.Helper()
	return service.NewRecipeService(newRecipeRepo(t), nil, nil)
}

func mustCreateRecipe(t *testing.T, svc service.RecipeService, ws, name, kind, recipe string) *service.RecipeDTO {
	t.Helper()
	dto, err := svc.Create(context.Background(), service.CreateRecipeParams{
		WorkspaceID: ws, UserID: "usr_1", Name: name, SourceKind: kind, Recipe: json.RawMessage(recipe),
	})
	if err != nil {
		t.Fatalf("create %q: %v", name, err)
	}
	return dto
}

func wantRecipeErr(t *testing.T, err, kind error, code string) {
	t.Helper()
	if !errors.Is(err, kind) || err.Error() != code {
		t.Fatalf("got %v, want %q (%v)", err, code, kind)
	}
}

func TestRecipeService_CreateCanonicalizesAndDropsWatermarkID(t *testing.T) {
	svc := newRecipeSvc(t)
	dto := mustCreateRecipe(t, svc, "ws_1", "  Web  ", "image",
		`{"version":1,"steps":[{"op":"watermark","watermark_asset_id":"wm_x"},{"op":"encode","format":"JPG"}]}`)

	if dto.Name != "Web" || dto.Builtin || dto.CreatedAt == nil {
		t.Fatalf("unexpected dto: %+v", dto)
	}
	got, _ := json.Marshal(dto.Recipe)
	want := `{"version":1,"steps":[{"op":"watermark","opacity":0.5},{"op":"encode","format":"jpeg","quality":85}]}`
	if string(got) != want {
		t.Fatalf("recipe = %s, want %s", got, want)
	}
}

func TestRecipeService_CreateValidation(t *testing.T) {
	long := strings.Repeat("x", 101)
	tests := []struct {
		name, recipeName, kind, recipe, wantCode string
	}{
		{"empty name", "  ", "image", imageResizeRecipe, "name_required"},
		{"long name", long, "image", imageResizeRecipe, "name_too_long"},
		{"bad kind", "a", "document", imageResizeRecipe, "invalid_source_kind"},
		{"no recipe", "a", "image", "", "recipe_required"},
		{
			"recipe does not fit kind",
			"a",
			"image",
			videoPadRecipe,
			"invalid_recipe: steps[1].format: incompatible_format",
		},
		{"malformed recipe", "a", "image", `{"steps":"nope"}`, "invalid_recipe: malformed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newRecipeSvc(t).Create(context.Background(), service.CreateRecipeParams{
				WorkspaceID: "ws_1", Name: tc.recipeName, SourceKind: tc.kind, Recipe: json.RawMessage(tc.recipe),
			})
			wantRecipeErr(t, err, apperr.ErrInvalidInput, tc.wantCode)
		})
	}
}

func TestRecipeService_NamesUniquePerWorkspaceCaseInsensitive(t *testing.T) {
	svc := newRecipeSvc(t)
	mustCreateRecipe(t, svc, "ws_1", "Square", "video", videoPadRecipe)

	_, err := svc.Create(context.Background(), service.CreateRecipeParams{
		WorkspaceID: "ws_1", Name: "square", SourceKind: "video", Recipe: json.RawMessage(videoPadRecipe),
	})
	wantRecipeErr(t, err, apperr.ErrConflict, "recipe_name_taken")

	// Same name in another workspace is fine.
	mustCreateRecipe(t, svc, "ws_2", "Square", "video", videoPadRecipe)
}

func TestRecipeService_ListBuiltinsFirstAndFilters(t *testing.T) {
	svc := newRecipeSvc(t)
	mustCreateRecipe(t, svc, "ws_1", "b image", "image", imageResizeRecipe)
	mustCreateRecipe(t, svc, "ws_1", "A video", "video", videoPadRecipe)
	mustCreateRecipe(t, svc, "ws_2", "other workspace", "image", imageResizeRecipe)

	all, err := svc.List(context.Background(), "ws_1", "")
	if err != nil {
		t.Fatal(err)
	}
	nBuiltin := len(transform.BuiltinRecipes())
	if len(all) != nBuiltin+2 {
		t.Fatalf("got %d recipes, want %d built-ins + 2", len(all), nBuiltin)
	}
	if !all[0].Builtin || all[nBuiltin].Name != "A video" || all[nBuiltin+1].Name != "b image" {
		t.Fatalf("unexpected order: first=%s, then %s, %s", all[0].ID, all[nBuiltin].Name, all[nBuiltin+1].Name)
	}

	images, err := svc.List(context.Background(), "ws_1", "image")
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].Name != "b image" {
		t.Fatalf("image filter returned %+v", images)
	}

	_, err = svc.List(context.Background(), "ws_1", "pdf")
	wantRecipeErr(t, err, apperr.ErrInvalidInput, "invalid_source_kind")
}

func TestRecipeService_GetBuiltinAndWorkspaceIsolation(t *testing.T) {
	svc := newRecipeSvc(t)
	b, err := svc.Get(context.Background(), "ws_1", "builtin:tiktok")
	if err != nil || !b.Builtin || b.Name != "TikTok" {
		t.Fatalf("builtin get: %+v, %v", b, err)
	}
	if _, err = svc.Get(context.Background(), "ws_1", "builtin:nope"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("unknown builtin: got %v, want not found", err)
	}

	mine := mustCreateRecipe(t, svc, "ws_1", "mine", "image", imageResizeRecipe)
	if _, err = svc.Get(context.Background(), "ws_2", mine.ID); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("cross-workspace get: got %v, want not found", err)
	}
	if err = svc.Delete(
		context.Background(),
		service.DeleteRecipeParams{WorkspaceID: "ws_2", ID: mine.ID},
	); !errors.Is(
		err,
		apperr.ErrNotFound,
	) {
		t.Fatalf("cross-workspace delete: got %v, want not found", err)
	}
}

func TestRecipeService_UpdatePartialAndRevalidatesAgainstKind(t *testing.T) {
	svc := newRecipeSvc(t)
	orig := mustCreateRecipe(t, svc, "ws_1", "orig", "image", imageResizeRecipe)

	name := "renamed"
	upd, err := svc.Update(
		context.Background(),
		service.UpdateRecipeParams{WorkspaceID: "ws_1", ID: orig.ID, Name: &name},
	)
	if err != nil {
		t.Fatal(err)
	}
	if upd.Name != "renamed" || len(upd.Recipe.Steps) != 2 {
		t.Fatalf("name-only update changed recipe: %+v", upd)
	}

	// The source kind is fixed: a video recipe cannot replace an image one.
	_, err = svc.Update(context.Background(), service.UpdateRecipeParams{
		WorkspaceID: "ws_1", ID: orig.ID, Recipe: json.RawMessage(videoPadRecipe),
	})
	wantRecipeErr(t, err, apperr.ErrInvalidInput, "invalid_recipe: steps[1].format: incompatible_format")

	upd, err = svc.Update(context.Background(), service.UpdateRecipeParams{
		WorkspaceID: "ws_1", ID: orig.ID,
		Recipe: json.RawMessage(`{"version":1,"steps":[{"op":"encode","format":"png"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if enc, _ := upd.Recipe.EncodeStep(); enc.Format != "png" || len(upd.Recipe.Steps) != 1 {
		t.Fatalf("recipe not replaced: %+v", upd.Recipe)
	}

	mustCreateRecipe(t, svc, "ws_1", "taken", "image", imageResizeRecipe)
	taken := "TAKEN"
	_, err = svc.Update(
		context.Background(),
		service.UpdateRecipeParams{WorkspaceID: "ws_1", ID: orig.ID, Name: &taken},
	)
	wantRecipeErr(t, err, apperr.ErrConflict, "recipe_name_taken")
}

func TestRecipeService_BuiltinsAreReadOnly(t *testing.T) {
	svc := newRecipeSvc(t)
	name := "mine now"
	_, err := svc.Update(
		context.Background(),
		service.UpdateRecipeParams{WorkspaceID: "ws_1", ID: "builtin:tiktok", Name: &name},
	)
	wantRecipeErr(t, err, apperr.ErrForbidden, "builtin_recipe_readonly")
	err = svc.Delete(context.Background(), service.DeleteRecipeParams{WorkspaceID: "ws_1", ID: "builtin:tiktok"})
	wantRecipeErr(t, err, apperr.ErrForbidden, "builtin_recipe_readonly")
}

func TestRecipeService_DeleteRemoves(t *testing.T) {
	svc := newRecipeSvc(t)
	dto := mustCreateRecipe(t, svc, "ws_1", "gone", "image", imageResizeRecipe)
	if err := svc.Delete(
		context.Background(),
		service.DeleteRecipeParams{WorkspaceID: "ws_1", ID: dto.ID},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(context.Background(), "ws_1", dto.ID); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("got %v after delete, want not found", err)
	}
}
