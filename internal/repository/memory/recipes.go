package memory

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/repository"
)

// RecipeRepo is a map-backed RecipeRepository for unit tests.
type RecipeRepo struct {
	mu    sync.RWMutex
	items map[string]repository.Recipe
}

func NewRecipeRepo() *RecipeRepo {
	return &RecipeRepo{items: make(map[string]repository.Recipe)}
}

// nameTakenLocked reports whether another recipe in the workspace has name
// (case-insensitive), mirroring the unique index. Caller holds r.mu.
func (r *RecipeRepo) nameTakenLocked(workspaceID, name, exceptID string) bool {
	for _, it := range r.items {
		if it.WorkspaceID == workspaceID && it.ID != exceptID && strings.EqualFold(it.Name, name) {
			return true
		}
	}
	return false
}

func (r *RecipeRepo) Create(_ context.Context, p repository.CreateRecipeParams) (repository.Recipe, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nameTakenLocked(p.WorkspaceID, p.Name, "") {
		return repository.Recipe{}, apperr.ErrConflict
	}
	now := time.Now().UTC()
	it := repository.Recipe{
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
		Name:        p.Name,
		Description: p.Description,
		SourceKind:  p.SourceKind,
		Recipe:      p.Recipe,
		CreatedBy:   p.CreatedBy,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	r.items[it.ID] = it
	return it, nil
}

func (r *RecipeRepo) Get(_ context.Context, workspaceID, id string) (repository.Recipe, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	it, ok := r.items[id]
	if !ok || it.WorkspaceID != workspaceID {
		return repository.Recipe{}, apperr.ErrNotFound
	}
	return it, nil
}

func (r *RecipeRepo) List(_ context.Context, workspaceID string) ([]repository.Recipe, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []repository.Recipe{}
	for _, it := range r.items {
		if it.WorkspaceID == workspaceID {
			out = append(out, it)
		}
	}
	slices.SortFunc(out, func(a, b repository.Recipe) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out, nil
}

func (r *RecipeRepo) Update(_ context.Context, p repository.UpdateRecipeParams) (repository.Recipe, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	it, ok := r.items[p.ID]
	if !ok || it.WorkspaceID != p.WorkspaceID {
		return repository.Recipe{}, apperr.ErrNotFound
	}
	if r.nameTakenLocked(p.WorkspaceID, p.Name, p.ID) {
		return repository.Recipe{}, apperr.ErrConflict
	}
	it.Name, it.Description, it.Recipe = p.Name, p.Description, p.Recipe
	it.UpdatedAt = time.Now().UTC()
	r.items[it.ID] = it
	return it, nil
}

func (r *RecipeRepo) Delete(_ context.Context, workspaceID, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	it, ok := r.items[id]
	if !ok || it.WorkspaceID != workspaceID {
		return apperr.ErrNotFound
	}
	delete(r.items, id)
	return nil
}
