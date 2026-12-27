package reposqlc

import (
	"context"
	"database/sql"
	"errors"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// RecipeRepo handles persistence for workspace-saved transform recipes.
// Every method is scoped by workspace ID.
type RecipeRepo struct {
	d *db.DB
}

// NewRecipeRepo returns a RecipeRepo backed by sqlc-generated queries.
func NewRecipeRepo(d *db.DB) *RecipeRepo {
	return &RecipeRepo{d: d}
}

// Create inserts a recipe. Returns apperr.ErrConflict when the workspace
// already has a recipe with the same name (case-insensitive).
func (r *RecipeRepo) Create(ctx context.Context, p repository.CreateRecipeParams) (repository.Recipe, error) {
	row, err := r.d.WQ.CreateRecipe(ctx, dbgen.CreateRecipeParams{
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
		Name:        p.Name,
		Description: p.Description,
		SourceKind:  p.SourceKind,
		Recipe:      p.Recipe,
		CreatedBy:   p.CreatedBy,
	})
	if err != nil {
		if isUniqueConstraintErr(err) {
			return repository.Recipe{}, apperr.ErrConflict
		}
		return repository.Recipe{}, err
	}
	return toRecipe(row), nil
}

// Get returns apperr.ErrNotFound when the recipe is not in the workspace.
func (r *RecipeRepo) Get(ctx context.Context, workspaceID, id string) (repository.Recipe, error) {
	row, err := r.d.RQ.GetRecipe(ctx, dbgen.GetRecipeParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.Recipe{}, apperr.ErrNotFound
		}
		return repository.Recipe{}, err
	}
	return toRecipe(row), nil
}

// List returns the workspace's recipes ordered by name.
func (r *RecipeRepo) List(ctx context.Context, workspaceID string) ([]repository.Recipe, error) {
	rows, err := r.d.RQ.ListRecipes(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.Recipe, 0, len(rows))
	for _, row := range rows {
		out = append(out, toRecipe(row))
	}
	return out, nil
}

// Update replaces name, description and recipe JSON. Returns
// apperr.ErrNotFound or apperr.ErrConflict (duplicate name).
func (r *RecipeRepo) Update(ctx context.Context, p repository.UpdateRecipeParams) (repository.Recipe, error) {
	row, err := r.d.WQ.UpdateRecipe(ctx, dbgen.UpdateRecipeParams{
		Name:        p.Name,
		Description: p.Description,
		Recipe:      p.Recipe,
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
	})
	if err != nil {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			return repository.Recipe{}, apperr.ErrNotFound
		case isUniqueConstraintErr(err):
			return repository.Recipe{}, apperr.ErrConflict
		}
		return repository.Recipe{}, err
	}
	return toRecipe(row), nil
}

// Delete returns apperr.ErrNotFound when the recipe is not in the workspace.
func (r *RecipeRepo) Delete(ctx context.Context, workspaceID, id string) error {
	n, err := r.d.WQ.DeleteRecipe(ctx, dbgen.DeleteRecipeParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		return err
	}
	if n == 0 {
		return apperr.ErrNotFound
	}
	return nil
}

func toRecipe(r dbgen.Recipe) repository.Recipe {
	return repository.Recipe{
		ID:          r.ID,
		WorkspaceID: r.WorkspaceID,
		Name:        r.Name,
		Description: r.Description,
		SourceKind:  r.SourceKind,
		Recipe:      r.Recipe,
		CreatedBy:   r.CreatedBy,
		CreatedAt:   r.CreatedAt,
		UpdatedAt:   r.UpdatedAt,
	}
}
