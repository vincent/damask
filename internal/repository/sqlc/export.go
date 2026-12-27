package reposqlc

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/repository"
)

// ---- ExportConfig repo ----

// ExportConfigRepo handles persistence for export_configs rows.
type ExportConfigRepo struct {
	d *db.DB
}

// NewExportConfigRepo creates a new sqlc-backed ExportConfigRepo.
func NewExportConfigRepo(d *db.DB) *ExportConfigRepo {
	return &ExportConfigRepo{d: d}
}

func (r *ExportConfigRepo) Create(ctx context.Context, p repository.ExportConfig) (repository.ExportConfig, error) {
	var quietMinutes *int64
	if p.QuietMinutes != nil {
		v := int64(*p.QuietMinutes)
		quietMinutes = &v
	}
	row, err := r.d.WQ.CreateExportConfig(ctx, dbgen.CreateExportConfigParams{
		ID:              p.ID,
		WorkspaceID:     p.WorkspaceID,
		ProjectID:       p.ProjectID,
		CreatedBy:       p.CreatedBy,
		Label:           p.Label,
		DestType:        p.DestType,
		DestConfig:      p.DestConfigEnc,
		Versions:        p.Versions,
		IncludeVariants: boolToInt64(p.IncludeVariants),
		ScheduleType:    p.ScheduleType,
		QuietMinutes:    quietMinutes,
		Enabled:         boolToInt64(p.Enabled),
	})
	if err != nil {
		return repository.ExportConfig{}, err
	}
	return mapExportConfig(row), nil
}

func (r *ExportConfigRepo) Get(ctx context.Context, workspaceID, id string) (repository.ExportConfig, error) {
	row, err := r.d.RQ.GetExportConfig(ctx, dbgen.GetExportConfigParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ExportConfig{}, apperr.ErrNotFound
		}
		return repository.ExportConfig{}, err
	}
	return mapExportConfig(row), nil
}

func (r *ExportConfigRepo) List(ctx context.Context, workspaceID string) ([]repository.ExportConfig, error) {
	rows, err := r.d.RQ.ListExportConfigs(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.ExportConfig, len(rows))
	for i, row := range rows {
		out[i] = mapExportConfig(row)
	}
	return out, nil
}

func (r *ExportConfigRepo) ListByProject(
	ctx context.Context,
	workspaceID, projectID string,
) ([]repository.ExportConfig, error) {
	rows, err := r.d.RQ.ListExportConfigsByProject(ctx, dbgen.ListExportConfigsByProjectParams{
		ProjectID:   projectID,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.ExportConfig, len(rows))
	for i, row := range rows {
		out[i] = mapExportConfig(row)
	}
	return out, nil
}

func (r *ExportConfigRepo) Update(ctx context.Context, p repository.ExportConfig) (repository.ExportConfig, error) {
	var quietMinutes *int64
	if p.QuietMinutes != nil {
		v := int64(*p.QuietMinutes)
		quietMinutes = &v
	}
	row, err := r.d.WQ.UpdateExportConfig(ctx, dbgen.UpdateExportConfigParams{
		ID:              p.ID,
		WorkspaceID:     p.WorkspaceID,
		Label:           p.Label,
		DestType:        p.DestType,
		DestConfig:      p.DestConfigEnc,
		Versions:        p.Versions,
		IncludeVariants: boolToInt64(p.IncludeVariants),
		ScheduleType:    p.ScheduleType,
		QuietMinutes:    quietMinutes,
		Enabled:         boolToInt64(p.Enabled),
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ExportConfig{}, apperr.ErrNotFound
		}
		return repository.ExportConfig{}, err
	}
	return mapExportConfig(row), nil
}

func (r *ExportConfigRepo) Delete(ctx context.Context, workspaceID, id string) error {
	return r.d.WQ.DeleteExportConfig(ctx, dbgen.DeleteExportConfigParams{ID: id, WorkspaceID: workspaceID})
}

func (r *ExportConfigRepo) SetLastRun(ctx context.Context, id string, p repository.ExportRunResult) error {
	return r.d.WQ.SetExportConfigLastRun(ctx, dbgen.SetExportConfigLastRunParams{
		ID:            id,
		LastRunAt:     &p.LastRunAt,
		LastRunStatus: &p.LastRunStatus,
		LastError:     p.LastError,
	})
}

func (r *ExportConfigRepo) ListDue(ctx context.Context) ([]repository.ExportConfig, error) {
	rows, err := r.d.RQ.ListDueExportConfigs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]repository.ExportConfig, len(rows))
	for i, row := range rows {
		out[i] = mapExportConfig(row)
	}
	return out, nil
}

// ---- ExportRun repo ----

// ExportRunRepo handles persistence for export_runs rows.
type ExportRunRepo struct {
	d *db.DB
}

// NewExportRunRepo creates a new sqlc-backed ExportRunRepo.
func NewExportRunRepo(d *db.DB) *ExportRunRepo {
	return &ExportRunRepo{d: d}
}

func (r *ExportRunRepo) Create(ctx context.Context, p repository.ExportRun) (repository.ExportRun, error) {
	row, err := r.d.WQ.CreateExportRun(ctx, dbgen.CreateExportRunParams{
		ID:             p.ID,
		ExportConfigID: p.ExportConfigID,
		WorkspaceID:    p.WorkspaceID,
		TriggeredBy:    p.TriggeredBy,
	})
	if err != nil {
		return repository.ExportRun{}, err
	}
	return mapExportRun(row), nil
}

func (r *ExportRunRepo) Get(ctx context.Context, workspaceID, id string) (repository.ExportRun, error) {
	row, err := r.d.RQ.GetExportRun(ctx, dbgen.GetExportRunParams{ID: id, WorkspaceID: workspaceID})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.ExportRun{}, apperr.ErrNotFound
		}
		return repository.ExportRun{}, err
	}
	return mapExportRun(row), nil
}

func (r *ExportRunRepo) List(ctx context.Context, configID string, limit, offset int) ([]repository.ExportRun, error) {
	rows, err := r.d.RQ.ListExportRuns(ctx, dbgen.ListExportRunsParams{
		ExportConfigID: configID,
		Limit:          int64(limit),
		Offset:         int64(offset),
	})
	if err != nil {
		return nil, err
	}
	out := make([]repository.ExportRun, len(rows))
	for i, row := range rows {
		out[i] = mapExportRun(row)
	}
	return out, nil
}

func (r *ExportRunRepo) Start(ctx context.Context, id string) error {
	return r.d.WQ.StartExportRun(ctx, id)
}

func (r *ExportRunRepo) UpdateProgress(ctx context.Context, id string, p repository.ExportProgress) error {
	return r.d.WQ.UpdateExportRunProgress(ctx, dbgen.UpdateExportRunProgressParams{
		ID:             id,
		AssetsExported: int64(p.AssetsExported),
		AssetsSkipped:  int64(p.AssetsSkipped),
		BytesWritten:   p.BytesWritten,
	})
}

func (r *ExportRunRepo) Finish(ctx context.Context, id string, p repository.ExportFinish) error {
	return r.d.WQ.FinishExportRun(ctx, dbgen.FinishExportRunParams{
		ID:             id,
		Status:         p.Status,
		AssetsTotal:    int64(p.AssetsTotal),
		AssetsExported: int64(p.AssetsExported),
		AssetsSkipped:  int64(p.AssetsSkipped),
		BytesWritten:   p.BytesWritten,
		Error:          p.Error,
	})
}

// ---- mappers ----

func mapExportConfig(row dbgen.ExportConfig) repository.ExportConfig {
	var quietMinutes *int
	if row.QuietMinutes != nil {
		v := int(*row.QuietMinutes)
		quietMinutes = &v
	}
	return repository.ExportConfig{
		ID:              row.ID,
		WorkspaceID:     row.WorkspaceID,
		ProjectID:       row.ProjectID,
		CreatedBy:       row.CreatedBy,
		Label:           row.Label,
		DestType:        row.DestType,
		DestConfigEnc:   row.DestConfig,
		Versions:        row.Versions,
		IncludeVariants: row.IncludeVariants == 1,
		ScheduleType:    row.ScheduleType,
		QuietMinutes:    quietMinutes,
		Enabled:         row.Enabled == 1,
		LastRunAt:       row.LastRunAt,
		LastRunStatus:   row.LastRunStatus,
		LastError:       row.LastError,
		CreatedAt:       row.CreatedAt,
		UpdatedAt:       row.UpdatedAt,
	}
}

func mapExportRun(row dbgen.ExportRun) repository.ExportRun {
	return repository.ExportRun{
		ID:             row.ID,
		ExportConfigID: row.ExportConfigID,
		WorkspaceID:    row.WorkspaceID,
		TriggeredBy:    row.TriggeredBy,
		Status:         row.Status,
		AssetsTotal:    int(row.AssetsTotal),
		AssetsExported: int(row.AssetsExported),
		AssetsSkipped:  int(row.AssetsSkipped),
		BytesWritten:   row.BytesWritten,
		Error:          row.Error,
		StartedAt:      row.StartedAt,
		CompletedAt:    row.CompletedAt,
		CreatedAt:      row.CreatedAt,
	}
}

// Ensure time is used (for SetLastRun).
var _ = time.Now
