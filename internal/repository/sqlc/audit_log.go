package reposqlc

import (
	"context"

	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// AuditLogRepo handles read access to asset_events/project_events/workspace_events for the
// audit trail and workspace activity feed. Writes go through audit.Writer, which
// stays a separate fire-and-forget path per docs/backend-architecture.md.
type AuditLogRepo struct {
	d *db.DB
}

// NewAuditLogRepo returns an AuditLogRepo backed by sqlc-generated queries.
func NewAuditLogRepo(d *db.DB) *AuditLogRepo {
	return &AuditLogRepo{d: d}
}

func anyArg(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ListAssetEvents returns events for a single asset, newest first.
func (r *AuditLogRepo) ListAssetEvents(
	ctx context.Context,
	params repository.ListAuditEventsParams,
) ([]repository.AuditEvent, error) {
	rows, err := r.d.RQ.ListAssetEvents(ctx, dbgen.ListAssetEventsParams{
		AssetID:     params.EntityID,
		WorkspaceID: params.WorkspaceID,
		Cursor:      anyArg(params.Cursor),
		EventType:   anyArg(params.EventType),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.AuditEvent, len(rows))
	for i, row := range rows {
		out[i] = repository.AuditEvent{
			ID:        row.ID,
			EntityID:  row.AssetID,
			EventType: row.EventType,
			Payload:   row.Payload,
			CreatedAt: row.CreatedAt,
			UserID:    row.UserID,
			UserName:  row.UserName,
			ActorType: row.ActorType,
		}
	}
	return out, nil
}

// ListProjectEvents returns events for a single project, newest first.
func (r *AuditLogRepo) ListProjectEvents(
	ctx context.Context,
	params repository.ListAuditEventsParams,
) ([]repository.AuditEvent, error) {
	rows, err := r.d.RQ.ListProjectEvents(ctx, dbgen.ListProjectEventsParams{
		ProjectID:   params.EntityID,
		WorkspaceID: params.WorkspaceID,
		Cursor:      anyArg(params.Cursor),
		EventType:   anyArg(params.EventType),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.AuditEvent, len(rows))
	for i, row := range rows {
		out[i] = repository.AuditEvent{
			ID:        row.ID,
			EntityID:  row.ProjectID,
			EventType: row.EventType,
			Payload:   row.Payload,
			CreatedAt: row.CreatedAt,
			UserID:    row.UserID,
			UserName:  row.UserName,
			ActorType: row.ActorType,
		}
	}
	return out, nil
}

//nolint:dupl // Asset and project event listing differ only by sqlc-generated row and param types.
func (r *AuditLogRepo) ListWorkspaceAssetEvents(
	ctx context.Context,
	params repository.ListAuditEventsParams,
) ([]repository.AuditEvent, error) {
	rows, err := r.d.RQ.ListWorkspaceAssetEvents(ctx, dbgen.ListWorkspaceAssetEventsParams{
		WorkspaceID: params.WorkspaceID,
		Cursor:      anyArg(params.Cursor),
		UserID:      anyArg(params.UserID),
		EventType:   anyArg(params.EventType),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.AuditEvent, len(rows))
	for i, row := range rows {
		out[i] = repository.AuditEvent{
			ID:        row.ID,
			EntityID:  row.AssetID,
			EventType: row.EventType,
			Payload:   row.Payload,
			CreatedAt: row.CreatedAt,
			UserID:    row.UserID,
			UserName:  row.UserName,
			ActorType: row.ActorType,
		}
	}
	return out, nil
}

//nolint:dupl // Asset and project event listing differ only by sqlc-generated row and param types.
func (r *AuditLogRepo) ListWorkspaceProjectEvents(
	ctx context.Context,
	params repository.ListAuditEventsParams,
) ([]repository.AuditEvent, error) {
	rows, err := r.d.RQ.ListWorkspaceProjectEvents(ctx, dbgen.ListWorkspaceProjectEventsParams{
		WorkspaceID: params.WorkspaceID,
		Cursor:      anyArg(params.Cursor),
		UserID:      anyArg(params.UserID),
		EventType:   anyArg(params.EventType),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.AuditEvent, len(rows))
	for i, row := range rows {
		out[i] = repository.AuditEvent{
			ID:        row.ID,
			EntityID:  row.ProjectID,
			EventType: row.EventType,
			Payload:   row.Payload,
			CreatedAt: row.CreatedAt,
			UserID:    row.UserID,
			UserName:  row.UserName,
			ActorType: row.ActorType,
		}
	}
	return out, nil
}

// ListWorkspaceLevelEvents returns workspace-level events (e.g. recipe
// changes) across the workspace, newest first. EntityType is set on each row.
func (r *AuditLogRepo) ListWorkspaceLevelEvents(
	ctx context.Context,
	params repository.ListAuditEventsParams,
) ([]repository.AuditEvent, error) {
	rows, err := r.d.RQ.ListWorkspaceLevelEvents(ctx, dbgen.ListWorkspaceLevelEventsParams{
		WorkspaceID: params.WorkspaceID,
		Cursor:      anyArg(params.Cursor),
		UserID:      anyArg(params.UserID),
		EventType:   anyArg(params.EventType),
		Limit:       params.Limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.AuditEvent, len(rows))
	for i, row := range rows {
		out[i] = repository.AuditEvent{
			ID:         row.ID,
			EntityType: row.EntityType,
			EntityID:   row.EntityID,
			EventType:  row.EventType,
			Payload:    row.Payload,
			CreatedAt:  row.CreatedAt,
			UserID:     row.UserID,
			UserName:   row.UserName,
			ActorType:  row.ActorType,
		}
	}
	return out, nil
}
