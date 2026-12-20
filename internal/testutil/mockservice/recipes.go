package mockservice

import (
	"context"

	"damask/server/internal/service"
)

// MockRecipeService is a function-field implementation of service.RecipeService.
type MockRecipeService struct {
	ListFn     func(ctx context.Context, workspaceID, sourceKind string) ([]service.RecipeDTO, error)
	GetFn      func(ctx context.Context, workspaceID, id string) (*service.RecipeDTO, error)
	CreateFn   func(ctx context.Context, p service.CreateRecipeParams) (*service.RecipeDTO, error)
	UpdateFn   func(ctx context.Context, p service.UpdateRecipeParams) (*service.RecipeDTO, error)
	DeleteFn   func(ctx context.Context, p service.DeleteRecipeParams) error
	GenerateFn func(ctx context.Context, p service.GenerateRecipeParams) (*service.GeneratedRecipeDTO, error)
}

func NewRecipeService() *MockRecipeService { return &MockRecipeService{} }

func (m *MockRecipeService) List(ctx context.Context, workspaceID, sourceKind string) ([]service.RecipeDTO, error) {
	if m.ListFn != nil {
		return m.ListFn(ctx, workspaceID, sourceKind)
	}
	return nil, nil
}

func (m *MockRecipeService) Get(ctx context.Context, workspaceID, id string) (*service.RecipeDTO, error) {
	if m.GetFn != nil {
		return m.GetFn(ctx, workspaceID, id)
	}
	return nil, nil //nolint:nilnil // mock
}

func (m *MockRecipeService) Create(ctx context.Context, p service.CreateRecipeParams) (*service.RecipeDTO, error) {
	if m.CreateFn != nil {
		return m.CreateFn(ctx, p)
	}
	return nil, nil //nolint:nilnil // mock
}

func (m *MockRecipeService) Update(ctx context.Context, p service.UpdateRecipeParams) (*service.RecipeDTO, error) {
	if m.UpdateFn != nil {
		return m.UpdateFn(ctx, p)
	}
	return nil, nil //nolint:nilnil // mock
}

func (m *MockRecipeService) Delete(ctx context.Context, p service.DeleteRecipeParams) error {
	if m.DeleteFn != nil {
		return m.DeleteFn(ctx, p)
	}
	return nil
}

func (m *MockRecipeService) Generate(
	ctx context.Context,
	p service.GenerateRecipeParams,
) (*service.GeneratedRecipeDTO, error) {
	if m.GenerateFn != nil {
		return m.GenerateFn(ctx, p)
	}
	return nil, nil //nolint:nilnil // mock
}
