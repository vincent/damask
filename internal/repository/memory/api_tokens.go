package memory

import (
	"context"
	"sort"
	"sync"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/repository"
)

// APITokenRepo is a map-backed APITokenRepository for unit tests.
type APITokenRepo struct {
	mu    sync.RWMutex
	items map[string]repository.APIToken
}

func NewAPITokenRepo() *APITokenRepo {
	return &APITokenRepo{items: make(map[string]repository.APIToken)}
}

func (r *APITokenRepo) Create(_ context.Context, p repository.CreateAPITokenParams) (repository.APIToken, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, t := range r.items {
		if t.TokenHash == p.TokenHash {
			return repository.APIToken{}, apperr.ErrConflict
		}
	}
	t := repository.APIToken{
		ID:          p.ID,
		WorkspaceID: p.WorkspaceID,
		UserID:      p.UserID,
		Name:        p.Name,
		TokenPrefix: p.TokenPrefix,
		TokenHash:   p.TokenHash,
		Role:        p.Role,
		ExpiresAt:   p.ExpiresAt,
		CreatedAt:   time.Now().UTC(),
	}
	r.items[t.ID] = t
	return t, nil
}

func (r *APITokenRepo) GetByHash(_ context.Context, hash string) (repository.APIToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, t := range r.items {
		if t.TokenHash == hash {
			return t, nil
		}
	}
	return repository.APIToken{}, apperr.ErrNotFound
}

func (r *APITokenRepo) ListByUser(_ context.Context, workspaceID, userID string) ([]repository.APIToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := []repository.APIToken{}
	for _, t := range r.items {
		if t.WorkspaceID == workspaceID && t.UserID == userID {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

func (r *APITokenRepo) Revoke(_ context.Context, workspaceID, userID, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.items[id]
	if !ok || t.WorkspaceID != workspaceID || t.UserID != userID || t.RevokedAt != nil {
		return apperr.ErrNotFound
	}
	now := time.Now().UTC()
	t.RevokedAt = &now
	r.items[id] = t
	return nil
}

func (r *APITokenRepo) Touch(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.items[id]; ok {
		now := time.Now().UTC()
		t.LastUsedAt = &now
		r.items[id] = t
	}
	return nil
}
