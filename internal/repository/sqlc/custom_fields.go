package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"

	"github.com/google/uuid"
)

// FieldRepo handles persistence for FieldDefinition records.
type FieldRepo struct {
	d *db.DB
}

// NewFieldRepo returns a FieldRepo backed by sqlc-generated queries.
func NewFieldRepo(d *db.DB) *FieldRepo {
	return &FieldRepo{d: d}
}

func (r *FieldRepo) GetByID(ctx context.Context, workspaceID, id string) (repository.FieldDefinition, error) {
	row, err := r.d.RQ.GetFieldDefinitionByID(ctx, dbgen.GetFieldDefinitionByIDParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.FieldDefinition{}, apperr.ErrNotFound
		}
		return repository.FieldDefinition{}, err
	}
	return toField(row), nil
}

func (r *FieldRepo) List(ctx context.Context, workspaceID, scope string) ([]repository.FieldDefinition, error) {
	rows, err := r.d.RQ.ListFieldDefinitions(ctx, dbgen.ListFieldDefinitionsParams{
		WorkspaceID: workspaceID,
		Scope:       scope,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.FieldDefinition, len(rows))
	for i, row := range rows {
		out[i] = toField(row)
	}
	return out, nil
}

func (r *FieldRepo) Create(ctx context.Context, f repository.FieldDefinition) (repository.FieldDefinition, error) {
	createdBy := ptrIfNonEmpty(f.CreatedBy)
	row, err := r.d.WQ.CreateFieldDefinition(ctx, dbgen.CreateFieldDefinitionParams{
		ID:                 f.ID,
		WorkspaceID:        f.WorkspaceID,
		CreatedBy:          createdBy,
		Scope:              f.Scope,
		Name:               f.Name,
		Key:                f.Key,
		FieldType:          f.FieldType,
		Options:            f.Options,
		Required:           boolToInt64(f.Required),
		Position:           f.Position,
		InheritFromProject: boolToInt64(f.InheritFromProject),
	})
	if err != nil {
		return repository.FieldDefinition{}, err
	}
	return toField(row), nil
}

func (r *FieldRepo) Update(ctx context.Context, f repository.FieldDefinition) (repository.FieldDefinition, error) {
	req := boolToInt64(f.Required)
	ifp := boolToInt64(f.InheritFromProject)
	row, err := r.d.WQ.UpdateFieldDefinition(ctx, dbgen.UpdateFieldDefinitionParams{
		ID:                 f.ID,
		WorkspaceID:        f.WorkspaceID,
		Name:               &f.Name,
		Options:            f.Options,
		Required:           &req,
		Position:           &f.Position,
		InheritFromProject: &ifp,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.FieldDefinition{}, apperr.ErrNotFound
		}
		return repository.FieldDefinition{}, err
	}
	return toField(row), nil
}

func (r *FieldRepo) SoftDelete(ctx context.Context, workspaceID, id string) error {
	return r.d.WQ.SoftDeleteFieldDefinition(ctx, dbgen.SoftDeleteFieldDefinitionParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
}

func (r *FieldRepo) CountByWorkspaceAndScope(ctx context.Context, workspaceID, scope string) (int64, error) {
	return r.d.RQ.CountFieldDefinitions(ctx, dbgen.CountFieldDefinitionsParams{
		WorkspaceID: workspaceID,
		Scope:       scope,
	})
}

func toField(f dbgen.FieldDefinition) repository.FieldDefinition {
	return repository.FieldDefinition{
		ID:                 f.ID,
		WorkspaceID:        f.WorkspaceID,
		CreatedBy:          stringValue(f.CreatedBy),
		Source:             f.Source,
		Scope:              f.Scope,
		Name:               f.Name,
		Key:                f.Key,
		FieldType:          f.FieldType,
		Options:            f.Options,
		Required:           f.Required != 0,
		Position:           f.Position,
		InheritFromProject: f.InheritFromProject != 0,
		CreatedAt:          parseCreatedAt(f.CreatedAt),
		UpdatedAt:          parseCreatedAt(f.UpdatedAt),
		DeletedAt:          f.DeletedAt,
	}
}

func boolToInt64(b bool) int64 {
	if b {
		return 1
	}
	return 0
}

func (r *FieldRepo) CountAssetValues(ctx context.Context, fieldID string) (int64, error) {
	return r.d.RQ.CountFieldDefinitionAssetValues(ctx, fieldID)
}

func (r *FieldRepo) CountProjectValues(ctx context.Context, fieldID string) (int64, error) {
	return r.d.RQ.CountFieldDefinitionProjectValues(ctx, fieldID)
}

func (r *FieldRepo) UpdatePosition(ctx context.Context, workspaceID, id string, position int64) error {
	return r.d.WQ.UpdateFieldDefinitionPosition(ctx, dbgen.UpdateFieldDefinitionPositionParams{
		Position:    position,
		ID:          id,
		WorkspaceID: workspaceID,
	})
}

// GetByKey returns the field definition with the given key in the workspace, or ErrNotFound.
func (r *FieldRepo) GetByKey(ctx context.Context, workspaceID, key string) (repository.FieldDefinition, error) {
	row, err := r.d.RQ.GetFieldDefinitionByKey(ctx, dbgen.GetFieldDefinitionByKeyParams{
		WorkspaceID: workspaceID,
		Key:         key,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.FieldDefinition{}, apperr.ErrNotFound
		}
		return repository.FieldDefinition{}, err
	}
	return toField(row), nil
}

// ListImageAssetIDs returns IDs of all image assets in the workspace.
func (r *FieldRepo) ListImageAssetIDs(ctx context.Context, workspaceID string) ([]string, error) {
	return r.d.RQ.ListImageAssetIDs(ctx, workspaceID)
}

// ListMissingExifField returns asset IDs that are image assets but lack a value for fieldID.
func (r *FieldRepo) ListMissingExifField(
	ctx context.Context,
	workspaceID, fieldID string,
	limit int64,
) ([]string, error) {
	return r.d.RQ.ListAssetsMissingExifField(ctx, dbgen.ListAssetsMissingExifFieldParams{
		FieldID:     fieldID,
		WorkspaceID: workspaceID,
		Limit:       limit,
	})
}

// EnsureSystemField idempotently creates a system-sourced (non-user-editable) asset
// field definition. A no-op if a definition with the same key already exists.
func (r *FieldRepo) EnsureSystemField(ctx context.Context, params repository.EnsureSystemFieldParams) error {
	return r.d.WQ.InsertSystemFieldDefinition(ctx, dbgen.InsertSystemFieldDefinitionParams{
		ID:          params.ID,
		WorkspaceID: params.WorkspaceID,
		Source:      params.Source,
		Name:        params.Name,
		Key:         params.Key,
		FieldType:   params.FieldType,
		Position:    params.Position,
	})
}

// ListBySource returns non-deleted field definitions for a given system source
// (e.g. "exif"), ordered by position.
func (r *FieldRepo) ListBySource(
	ctx context.Context,
	workspaceID, source string,
) ([]repository.FieldDefinition, error) {
	rows, err := r.d.RQ.GetSystemFieldsBySource(ctx, dbgen.GetSystemFieldsBySourceParams{
		WorkspaceID: workspaceID,
		Source:      source,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.FieldDefinition, len(rows))
	for i, row := range rows {
		out[i] = toField(row)
	}
	return out, nil
}

// InheritProjectFields copies inheritable project field values to a newly created asset.
// It is a no-op when there are no inheritable definitions or the project has no values set.
func (r *FieldRepo) InheritProjectFields(ctx context.Context, workspaceID, assetID, projectID, userID string) error {
	defs, err := r.d.RQ.ListInheritableAssetFieldDefinitions(ctx, workspaceID)
	if err != nil {
		return err
	}
	for _, def := range defs {
		pv, pvErr := r.d.RQ.GetProjectFieldValue(ctx, dbgen.GetProjectFieldValueParams{
			ProjectID: projectID,
			FieldID:   def.ID,
		})
		if pvErr != nil {
			continue // no value set on project for this field — skip
		}
		if _, err = r.d.WQ.UpsertAssetFieldValue(ctx, dbgen.UpsertAssetFieldValueParams{
			ID:           uuid.NewString(),
			AssetID:      assetID,
			FieldID:      def.ID,
			ValueText:    pv.ValueText,
			ValueNumber:  pv.ValueNumber,
			ValueDate:    pv.ValueDate,
			ValueBoolean: pv.ValueBoolean,
			CreatedBy:    ptrIfNonEmpty(userID),
		}); err != nil {
			slog.ErrorContext(ctx, "field inheritance: upsert asset field",
				"workspace_id", workspaceID, "asset_id", assetID,
				"project_id", projectID, "field_id", def.ID, "error", err)
		}
	}
	return nil
}

// -- AssetFieldRepo -----------------------------------------------------

// AssetFieldRepo handles persistence for asset field values.
type AssetFieldRepo struct {
	d *db.DB
}

// NewAssetFieldRepo returns an AssetFieldRepo backed by sqlc-generated queries.
func NewAssetFieldRepo(d *db.DB) *AssetFieldRepo {
	return &AssetFieldRepo{d: d}
}

func (r *AssetFieldRepo) GetValues(ctx context.Context, assetID string) ([]repository.FieldValue, error) {
	rows, err := r.d.RQ.GetAssetFieldValues(ctx, assetID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.FieldValue, len(rows))
	for i, row := range rows {
		out[i] = toFieldValue(
			row.FieldID,
			row.FieldKey,
			row.FieldName,
			row.FieldType,
			row.FieldSource,
			row.FieldOptions,
			row.ValueText,
			row.ValueNumber,
			row.ValueDate,
			row.ValueBoolean,
			row.DefinitionDeleted,
		)
	}
	return out, nil
}

func (r *AssetFieldRepo) DeleteValue(ctx context.Context, assetID, fieldID string) error {
	return r.d.WQ.DeleteAssetFieldValue(ctx, dbgen.DeleteAssetFieldValueParams{AssetID: assetID, FieldID: fieldID})
}

func (r *AssetFieldRepo) UpsertValue(ctx context.Context, assetID string, p repository.SetFieldValueParams) error {
	_, err := r.d.WQ.UpsertAssetFieldValue(ctx, dbgen.UpsertAssetFieldValueParams{
		ID:           uuid.NewString(),
		AssetID:      assetID,
		FieldID:      p.FieldID,
		ValueText:    p.ValueText,
		ValueNumber:  p.ValueNumber,
		ValueDate:    p.ValueDate,
		ValueBoolean: p.ValueBoolean,
		CreatedBy:    ptrIfNonEmpty(p.CreatedBy),
	})
	return err
}

func ptrIfNonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func stringValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// -- ProjectFieldRepo ---------------------------------------------------

// ProjectFieldRepo handles persistence for project field values.
type ProjectFieldRepo struct {
	d *db.DB
}

// NewProjectFieldRepo returns a ProjectFieldRepo backed by sqlc-generated queries.
func NewProjectFieldRepo(d *db.DB) *ProjectFieldRepo {
	return &ProjectFieldRepo{d: d}
}

func (r *ProjectFieldRepo) GetValues(ctx context.Context, projectID string) ([]repository.FieldValue, error) {
	rows, err := r.d.RQ.GetProjectFieldValues(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.FieldValue, len(rows))
	for i, row := range rows {
		out[i] = toFieldValue(row.FieldID, row.FieldKey, row.FieldName, row.FieldType, "", row.FieldOptions,
			row.ValueText, row.ValueNumber, row.ValueDate, row.ValueBoolean, row.DefinitionDeleted)
	}
	return out, nil
}

func (r *ProjectFieldRepo) DeleteValue(ctx context.Context, projectID, fieldID string) error {
	return r.d.WQ.DeleteProjectFieldValue(
		ctx,
		dbgen.DeleteProjectFieldValueParams{ProjectID: projectID, FieldID: fieldID},
	)
}

func (r *ProjectFieldRepo) UpsertValue(ctx context.Context, projectID string, p repository.SetFieldValueParams) error {
	_, err := r.d.WQ.UpsertProjectFieldValue(ctx, dbgen.UpsertProjectFieldValueParams{
		ID:           uuid.NewString(),
		ProjectID:    projectID,
		FieldID:      p.FieldID,
		ValueText:    p.ValueText,
		ValueNumber:  p.ValueNumber,
		ValueDate:    p.ValueDate,
		ValueBoolean: p.ValueBoolean,
		CreatedBy:    p.CreatedBy,
	})
	return err
}

// PurgeExpired hard-deletes field definitions soft-deleted for more than 30 days,
// including their asset and project field values. Returns the number of definitions deleted.
func (r *FieldRepo) PurgeExpired(ctx context.Context) (int, error) {
	ids, err := r.d.WQ.HardDeleteExpiredFieldDefinitions(ctx)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}

	err = r.d.InTx(ctx, func(tx *db.DB) error {
		for _, id := range ids {
			if delErr := tx.WQ.DeleteAssetFieldValuesByField(ctx, id); delErr != nil {
				return delErr
			}
			if delErr := tx.WQ.DeleteProjectFieldValuesByField(ctx, id); delErr != nil {
				return delErr
			}
			if delErr := tx.WQ.HardDeleteFieldDefinition(ctx, id); delErr != nil {
				return delErr
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return len(ids), nil
}

func toFieldValue(fieldID, fieldKey, fieldName, fieldType, fieldSource string, fieldOptions *string,
	valueText *string, valueNumber *float64, valueDate *string, valueBoolean *int64, definitionDeleted int64,
) repository.FieldValue {
	return repository.FieldValue{
		FieldID:           fieldID,
		FieldKey:          fieldKey,
		FieldName:         fieldName,
		FieldType:         fieldType,
		FieldSource:       fieldSource,
		FieldOptions:      fieldOptions,
		ValueText:         valueText,
		ValueNumber:       valueNumber,
		ValueDate:         valueDate,
		ValueBoolean:      valueBoolean,
		DefinitionDeleted: definitionDeleted != 0,
	}
}
