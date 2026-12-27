package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"damask/server/internal/apperr"
	"damask/server/internal/audit"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/transform"

	"github.com/google/uuid"
)

const (
	maxRecipeNameLength        = 100
	maxRecipeDescriptionLength = 500
)

// recipeError carries a short, stable code (the message the client sees) and
// unwraps to an apperr sentinel that decides the HTTP status.
type recipeError struct {
	code string
	kind error
}

func (e *recipeError) Error() string { return e.code }
func (e *recipeError) Unwrap() error { return e.kind }

func recipeInvalid(code string) error { return &recipeError{code: code, kind: apperr.ErrInvalidInput} }

var (
	errRecipeBuiltinReadOnly = &recipeError{code: "builtin_recipe_readonly", kind: apperr.ErrForbidden}
	errRecipeNameTaken       = &recipeError{code: "recipe_name_taken", kind: apperr.ErrConflict}
)

// RecipeDTO is a saved or built-in recipe.
type RecipeDTO struct {
	ID          string
	Name        string
	Description string
	SourceKind  string
	Builtin     bool
	Recipe      transform.Recipe
	CreatedAt   *time.Time // nil for built-ins
	UpdatedAt   *time.Time // nil for built-ins
}

// CreateRecipeParams is the input for RecipeService.Create.
type CreateRecipeParams struct {
	WorkspaceID string
	UserID      string
	Name        string
	Description string
	SourceKind  string
	Recipe      json.RawMessage
}

// UpdateRecipeParams is the input for RecipeService.Update. Nil/empty fields
// are left unchanged.
type UpdateRecipeParams struct {
	WorkspaceID string
	UserID      string // actor, for the audit log
	ID          string
	Name        *string
	Description *string
	Recipe      json.RawMessage
}

// DeleteRecipeParams is the input for RecipeService.Delete.
type DeleteRecipeParams struct {
	WorkspaceID string
	UserID      string // actor, for the audit log
	ID          string
}

type recipeService struct {
	recipes *reposqlc.RecipeRepo
	audit   audit.Writer
	model   RecipeTextModel // nil disables Generate (ai_not_configured)
}

// NewRecipeService returns a RecipeService.
// Create, update and delete are recorded as workspace-level audit events.
// model powers Generate (text to recipe); nil disables it.
func NewRecipeService(recipes *reposqlc.RecipeRepo, aw audit.Writer, model RecipeTextModel) RecipeService {
	if aw == nil {
		aw = audit.NopWriter{}
	}
	return &recipeService{recipes: recipes, audit: aw, model: model}
}

// List returns the built-in recipes followed by the workspace's recipes,
// optionally filtered by source kind ("" = all).
func (s *recipeService) List(ctx context.Context, workspaceID, sourceKind string) ([]RecipeDTO, error) {
	if sourceKind != "" && !validRecipeSourceKind(sourceKind) {
		return nil, recipeInvalid("invalid_source_kind")
	}
	out := []RecipeDTO{}
	for _, b := range transform.BuiltinRecipes() {
		if sourceKind == "" || b.SourceKind == sourceKind {
			out = append(out, builtinRecipeDTO(b))
		}
	}
	rows, err := s.recipes.List(ctx, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list recipes: %w", err)
	}
	for _, row := range rows {
		if sourceKind != "" && row.SourceKind != sourceKind {
			continue
		}
		dto, dtoErr := recipeDTO(row)
		if dtoErr != nil {
			return nil, dtoErr
		}
		out = append(out, *dto)
	}
	return out, nil
}

func (s *recipeService) Get(ctx context.Context, workspaceID, id string) (*RecipeDTO, error) {
	if b, ok := lookupBuiltinRecipe(id); ok {
		dto := builtinRecipeDTO(b)
		return &dto, nil
	}
	row, err := s.recipes.Get(ctx, workspaceID, id)
	if err != nil {
		return nil, err
	}
	return recipeDTO(row)
}

func (s *recipeService) Create(ctx context.Context, p CreateRecipeParams) (*RecipeDTO, error) {
	name, err := normalizeRecipeName(p.Name)
	if err != nil {
		return nil, err
	}
	desc, err := normalizeRecipeDescription(p.Description)
	if err != nil {
		return nil, err
	}
	if !validRecipeSourceKind(p.SourceKind) {
		return nil, recipeInvalid("invalid_source_kind")
	}
	recipeJSON, err := canonicalSavedRecipe(p.Recipe, p.SourceKind)
	if err != nil {
		return nil, err
	}
	var createdBy *string
	if p.UserID != "" {
		createdBy = &p.UserID
	}
	row, err := s.recipes.Create(ctx, repository.CreateRecipeParams{
		ID:          uuid.NewString(),
		WorkspaceID: p.WorkspaceID,
		Name:        name,
		Description: desc,
		SourceKind:  p.SourceKind,
		Recipe:      recipeJSON,
		CreatedBy:   createdBy,
	})
	if err != nil {
		return nil, mapRecipeRepoErr(err)
	}
	s.writeRecipeEvent(ctx, row.WorkspaceID, p.UserID, row.ID, audit.EventRecipeCreated, audit.RecipeCreatedPayload{
		V: 1, Name: row.Name, SourceKind: row.SourceKind,
	})
	return recipeDTO(row)
}

func (s *recipeService) Update(ctx context.Context, p UpdateRecipeParams) (*RecipeDTO, error) {
	if isBuiltinRecipeID(p.ID) {
		return nil, errRecipeBuiltinReadOnly
	}
	cur, err := s.recipes.Get(ctx, p.WorkspaceID, p.ID)
	if err != nil {
		return nil, err
	}
	upd := repository.UpdateRecipeParams{
		ID:          cur.ID,
		WorkspaceID: cur.WorkspaceID,
		Name:        cur.Name,
		Description: cur.Description,
		Recipe:      cur.Recipe,
	}
	if p.Name != nil {
		if upd.Name, err = normalizeRecipeName(*p.Name); err != nil {
			return nil, err
		}
	}
	if p.Description != nil {
		if upd.Description, err = normalizeRecipeDescription(*p.Description); err != nil {
			return nil, err
		}
	}
	if len(p.Recipe) > 0 {
		// The source kind is fixed at creation; the new recipe must fit it.
		if upd.Recipe, err = canonicalSavedRecipe(p.Recipe, cur.SourceKind); err != nil {
			return nil, err
		}
	}
	row, err := s.recipes.Update(ctx, upd)
	if err != nil {
		return nil, mapRecipeRepoErr(err)
	}
	if changed := changedRecipeFields(cur, upd); len(changed) > 0 {
		payload := audit.RecipeUpdatedPayload{V: 1, Name: row.Name, Changed: changed}
		if row.Name != cur.Name {
			payload.BeforeName = cur.Name
		}
		s.writeRecipeEvent(ctx, row.WorkspaceID, p.UserID, row.ID, audit.EventRecipeUpdated, payload)
	}
	return recipeDTO(row)
}

func (s *recipeService) Delete(ctx context.Context, p DeleteRecipeParams) error {
	if isBuiltinRecipeID(p.ID) {
		return errRecipeBuiltinReadOnly
	}
	// Read first so the audit event can name the deleted recipe.
	cur, err := s.recipes.Get(ctx, p.WorkspaceID, p.ID)
	if err != nil {
		return err
	}
	if err = s.recipes.Delete(ctx, p.WorkspaceID, p.ID); err != nil {
		return err
	}
	s.writeRecipeEvent(ctx, p.WorkspaceID, p.UserID, cur.ID, audit.EventRecipeDeleted, audit.RecipeDeletedPayload{
		V: 1, Name: cur.Name, SourceKind: cur.SourceKind,
	})
	return nil
}

// changedRecipeFields lists the user-visible fields an update changed.
func changedRecipeFields(cur repository.Recipe, upd repository.UpdateRecipeParams) []string {
	var changed []string
	if upd.Name != cur.Name {
		changed = append(changed, "name")
	}
	if upd.Description != cur.Description {
		changed = append(changed, "description")
	}
	if upd.Recipe != cur.Recipe {
		changed = append(changed, "recipe")
	}
	return changed
}

func (s *recipeService) writeRecipeEvent(
	ctx context.Context,
	workspaceID, userID, recipeID, eventType string,
	payload any,
) {
	e := audit.WorkspaceEvent{
		WorkspaceID: workspaceID,
		EntityType:  audit.EntityTypeRecipe,
		EntityID:    recipeID,
		ActorType:   audit.ActorTypeUser,
		EventType:   eventType,
		Payload:     payload,
	}
	if userID != "" {
		e.UserID = &userID
	} else {
		e.ActorType = audit.ActorTypeSystem
	}
	s.audit.WriteWorkspace(ctx, e)
}

// canonicalSavedRecipe validates raw against the source kind and returns the
// canonical JSON to store. Watermark asset IDs are dropped: the watermark is
// resolved from the workspace tag each time a variant is created.
func canonicalSavedRecipe(raw json.RawMessage, sourceKind string) (string, error) {
	if len(raw) == 0 {
		return "", recipeInvalid("recipe_required")
	}
	r, err := transform.ParseRecipe(raw)
	if err == nil {
		r, err = transform.NormalizeRecipeForKind(r, sourceKind)
	}
	if err != nil {
		return "", recipeInvalid(err.Error())
	}
	for i := range r.Steps {
		r.Steps[i].WatermarkAssetID = ""
	}
	b, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("marshal recipe: %w", err)
	}
	return string(b), nil
}

func normalizeRecipeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", recipeInvalid("name_required")
	case utf8.RuneCountInString(name) > maxRecipeNameLength:
		return "", recipeInvalid("name_too_long")
	}
	return name, nil
}

func normalizeRecipeDescription(desc string) (string, error) {
	desc = strings.TrimSpace(desc)
	if utf8.RuneCountInString(desc) > maxRecipeDescriptionLength {
		return "", recipeInvalid("description_too_long")
	}
	return desc, nil
}

func validRecipeSourceKind(kind string) bool {
	switch kind {
	case transform.FormatKindImage, transform.FormatKindVideo, transform.FormatKindAudio:
		return true
	}
	return false
}

func mapRecipeRepoErr(err error) error {
	if errors.Is(err, apperr.ErrConflict) {
		return errRecipeNameTaken
	}
	return err
}

func isBuiltinRecipeID(id string) bool {
	return strings.HasPrefix(id, transform.BuiltinRecipeIDPrefix)
}

func lookupBuiltinRecipe(id string) (transform.BuiltinRecipe, bool) {
	if !isBuiltinRecipeID(id) {
		return transform.BuiltinRecipe{}, false
	}
	for _, b := range transform.BuiltinRecipes() {
		if b.ID == id {
			return b, true
		}
	}
	return transform.BuiltinRecipe{}, false
}

func builtinRecipeDTO(b transform.BuiltinRecipe) RecipeDTO {
	return RecipeDTO{
		ID:          b.ID,
		Name:        b.Name,
		Description: b.Description,
		SourceKind:  b.SourceKind,
		Builtin:     true,
		Recipe:      b.Recipe,
	}
}

func recipeDTO(row repository.Recipe) (*RecipeDTO, error) {
	r, err := transform.ParseRecipe([]byte(row.Recipe))
	if err != nil {
		return nil, fmt.Errorf("stored recipe %s is invalid: %w", row.ID, err)
	}
	created, updated := row.CreatedAt, row.UpdatedAt
	return &RecipeDTO{
		ID:          row.ID,
		Name:        row.Name,
		Description: row.Description,
		SourceKind:  row.SourceKind,
		Recipe:      r,
		CreatedAt:   &created,
		UpdatedAt:   &updated,
	}, nil
}
