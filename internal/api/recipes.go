package api

import (
	"errors"
	"log/slog"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/service"
	"damask/server/internal/transform"

	"github.com/gofiber/fiber/v3"
)

// RecipeResponse is the JSON shape of a saved or built-in recipe.
type RecipeResponse struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// SourceKind is the asset kind the recipe applies to.
	SourceKind string `enums:"image,video,audio" json:"source_kind"`
	// Builtin recipes ship with the server and are read-only.
	Builtin bool             `json:"builtin"`
	Recipe  transform.Recipe `json:"recipe"`
	// CreatedAt and UpdatedAt are empty for built-in recipes.
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// ListRecipesResponse is the response for GET /api/v1/recipes.
type ListRecipesResponse struct {
	Recipes []RecipeResponse `json:"recipes"`
}

func recipeDTOToResponse(d *service.RecipeDTO) RecipeResponse {
	resp := RecipeResponse{
		ID:          d.ID,
		Name:        d.Name,
		Description: d.Description,
		SourceKind:  d.SourceKind,
		Builtin:     d.Builtin,
		Recipe:      d.Recipe,
	}
	if d.CreatedAt != nil {
		resp.CreatedAt = d.CreatedAt.Format(time.RFC3339)
	}
	if d.UpdatedAt != nil {
		resp.UpdatedAt = d.UpdatedAt.Format(time.RFC3339)
	}
	return resp
}

// handleListRecipes handles GET /api/v1/recipes.
//
// @Summary List recipes
// @Description Returns the read-only built-in recipes followed by the workspace's saved recipes (by name). Use the recipe JSON as the params of a <code>recipe</code> variant.
// @Tags Recipes
// @Produce json
// @Security BearerAuth
// @Param source_kind query string false "Only recipes for this asset kind" Enums(image, video, audio)
// @Success 200 {object} ListRecipesResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 422 {object} ErrorResponse "invalid_source_kind"
// @Router /api/v1/recipes [get].
func (s *Server) handleListRecipes(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	dtos, err := s.recipes.List(c.Context(), claims.WorkspaceID, c.Query("source_kind"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := ListRecipesResponse{Recipes: make([]RecipeResponse, 0, len(dtos))}
	for i := range dtos {
		out.Recipes = append(out.Recipes, recipeDTOToResponse(&dtos[i]))
	}
	return c.JSON(out)
}

// handleGetRecipe handles GET /api/v1/recipes/:id.
//
// @Summary Get a recipe
// @Tags Recipes
// @Produce json
// @Security BearerAuth
// @Param id path string true "Recipe ID (built-in IDs start with builtin:)"
// @Success 200 {object} RecipeResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 404 {object} ErrorResponse "Recipe not found"
// @Router /api/v1/recipes/{id} [get].
func (s *Server) handleGetRecipe(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	dto, err := s.recipes.Get(c.Context(), claims.WorkspaceID, c.Params("id"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(recipeDTOToResponse(dto))
}

// handleCreateRecipe handles POST /api/v1/recipes.
//
// @Summary Save a recipe
// @Description Validates the recipe against its source kind and stores its canonical form. Watermark asset IDs are not stored; the watermark is resolved from the workspace watermark tag when a variant is created. Names are unique per workspace (case-insensitive). Requires editor role or above.
// @Tags Recipes
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body CreateRecipeRequest true "Recipe"
// @Success 201 {object} RecipeResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Not an editor"
// @Failure 409 {object} ErrorResponse "recipe_name_taken"
// @Failure 422 {object} ErrorResponse "Validation failed, e.g. invalid_recipe: steps[0].op: unknown_op"
// @Router /api/v1/recipes [post].
func (s *Server) handleCreateRecipe(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	body, ok := decodeAndValidate(c, &CreateRecipeRequest{})
	if !ok {
		return nil
	}
	dto, err := s.recipes.Create(c.Context(), service.CreateRecipeParams{
		WorkspaceID: claims.WorkspaceID,
		UserID:      claims.UserID,
		Name:        body.Name,
		Description: body.Description,
		SourceKind:  body.SourceKind,
		Recipe:      body.Recipe,
	})
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(recipeDTOToResponse(dto))
}

// handleUpdateRecipe handles PUT /api/v1/recipes/:id.
//
// @Summary Update a recipe
// @Description Changes only the fields present in the body. The source kind is fixed at creation. Existing variants keep the recipe they were created with. Built-in recipes are read-only (403). Requires editor role or above.
// @Tags Recipes
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Recipe ID"
// @Param body body UpdateRecipeRequest true "Fields to change"
// @Success 200 {object} RecipeResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Not an editor, or builtin_recipe_readonly"
// @Failure 404 {object} ErrorResponse "Recipe not found"
// @Failure 409 {object} ErrorResponse "recipe_name_taken"
// @Failure 422 {object} ErrorResponse "Validation failed"
// @Router /api/v1/recipes/{id} [put].
func (s *Server) handleUpdateRecipe(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	body, ok := decodeAndValidate(c, &UpdateRecipeRequest{})
	if !ok {
		return nil
	}
	dto, err := s.recipes.Update(c.Context(), service.UpdateRecipeParams{
		WorkspaceID: claims.WorkspaceID,
		UserID:      claims.UserID,
		ID:          c.Params("id"),
		Name:        body.Name,
		Description: body.Description,
		Recipe:      body.Recipe,
	})
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(recipeDTOToResponse(dto))
}

// handleDeleteRecipe handles DELETE /api/v1/recipes/:id.
//
// @Summary Delete a recipe
// @Description Existing variants created from the recipe are not affected. Built-in recipes are read-only (403). Requires editor role or above.
// @Tags Recipes
// @Security BearerAuth
// @Param id path string true "Recipe ID"
// @Success 204
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Not an editor, or builtin_recipe_readonly"
// @Failure 404 {object} ErrorResponse "Recipe not found"
// @Router /api/v1/recipes/{id} [delete].
func (s *Server) handleDeleteRecipe(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	err := s.recipes.Delete(c.Context(), service.DeleteRecipeParams{
		WorkspaceID: claims.WorkspaceID,
		UserID:      claims.UserID,
		ID:          c.Params("id"),
	})
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// GeneratedRecipeResponse is the response for POST /api/v1/recipes/generate.
type GeneratedRecipeResponse struct {
	// Recipe is validated for the requested source kind but not saved.
	Recipe transform.Recipe `json:"recipe"`
	// Notes explains assumptions or parts of the request the recipe cannot
	// express, in the request's language. May be empty.
	Notes string `json:"notes"`
}

// handleGenerateRecipe handles POST /api/v1/recipes/generate.
//
// @Summary Generate a recipe from a description
// @Description Uses the workspace's AI provider (OpenRouter) to turn a plain-language description into a recipe for the given asset kind. The result is validated like a saved recipe but is not stored. Pass the recipe being edited as <code>recipe</code> to modify it. Requires editor role or above.
// @Tags Recipes
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body GenerateRecipeRequest true "Description and asset kind"
// @Success 200 {object} GeneratedRecipeResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Not an editor"
// @Failure 409 {object} ErrorResponse "ai_not_configured: no AI provider key for the workspace"
// @Failure 422 {object} ErrorResponse "Validation failed (prompt_required, prompt_too_long, invalid_source_kind) or ai_recipe_invalid"
// @Failure 502 {object} ErrorResponse "ai_unavailable: the AI provider call failed"
// @Router /api/v1/recipes/generate [post].
func (s *Server) handleGenerateRecipe(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	body, ok := decodeAndValidate(c, &GenerateRecipeRequest{})
	if !ok {
		return nil
	}
	out, err := s.recipes.Generate(c.Context(), service.GenerateRecipeParams{
		WorkspaceID: claims.WorkspaceID,
		SourceKind:  body.SourceKind,
		Prompt:      body.Prompt,
		Current:     body.Recipe,
	})
	if errors.Is(err, service.ErrRecipeAIUnavailable) {
		slog.WarnContext(c.Context(), "recipe ai: provider call failed",
			"workspace_id", claims.WorkspaceID, "error", err)
		return errRes(c, fiber.StatusBadGateway, service.ErrRecipeAIUnavailable.Error())
	}
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(GeneratedRecipeResponse{Recipe: out.Recipe, Notes: out.Notes})
}
