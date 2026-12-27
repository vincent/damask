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

// ProjectRepo handles persistence for Project records.
type ProjectRepo struct {
	d *db.DB
}

// NewProjectRepo returns a ProjectRepo backed by sqlc-generated queries.
func NewProjectRepo(d *db.DB) *ProjectRepo {
	return &ProjectRepo{d: d}
}

func (r *ProjectRepo) GetByID(ctx context.Context, workspaceID, id string) (repository.Project, error) {
	row, err := r.d.RQ.GetProjectByID(ctx, dbgen.GetProjectByIDParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.Project{}, apperr.ErrNotFound
		}
		return repository.Project{}, err
	}
	return toProject(row), nil
}

// List returns all projects with their asset counts.
func (r *ProjectRepo) List(ctx context.Context, workspaceID string) ([]repository.ProjectWithCount, error) {
	rows, err := r.d.RQ.ListProjectsWithCount(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	out := make([]repository.ProjectWithCount, len(rows))
	for i, row := range rows {
		out[i] = repository.ProjectWithCount{
			Project: repository.Project{
				ID:             row.ID,
				WorkspaceID:    row.WorkspaceID,
				Name:           row.Name,
				Description:    row.Description,
				Color:          row.Color,
				CoverAssetID:   row.CoverAssetID,
				CoverVersionID: row.CoverVersionID,
				Guidelines:     row.Guidelines,
				CreatedAt:      row.CreatedAt,
				UpdatedAt:      row.UpdatedAt,
			},
			AssetCount: row.AssetCount,
		}
	}
	return out, nil
}

func (r *ProjectRepo) Create(ctx context.Context, p repository.Project) (repository.Project, error) {
	row, err := r.d.WQ.CreateProject(ctx, dbgen.CreateProjectParams{
		ID:           p.ID,
		WorkspaceID:  p.WorkspaceID,
		Name:         p.Name,
		Description:  p.Description,
		Color:        p.Color,
		CoverAssetID: p.CoverAssetID,
	})
	if err != nil {
		return repository.Project{}, err
	}
	return toProject(row), nil
}

func (r *ProjectRepo) Update(ctx context.Context, p repository.Project) (repository.Project, error) {
	row, err := r.d.WQ.UpdateProject(ctx, dbgen.UpdateProjectParams{
		ID:           p.ID,
		WorkspaceID:  p.WorkspaceID,
		Name:         &p.Name,
		Description:  p.Description,
		Color:        p.Color,
		CoverAssetID: p.CoverAssetID,
		Guidelines:   p.Guidelines,
	})
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return repository.Project{}, apperr.ErrNotFound
		}
		return repository.Project{}, err
	}
	return toProject(row), nil
}

// Delete removes the project row. The caller is responsible for calling
// NullifyAssets inside the same transaction before calling Delete.
func (r *ProjectRepo) Delete(ctx context.Context, workspaceID, id string) error {
	return r.d.WQ.DeleteProject(ctx, dbgen.DeleteProjectParams{
		ID:          id,
		WorkspaceID: workspaceID,
	})
}

// NullifyAssets sets project_id = NULL on all assets in the project.
// Must be called inside a transaction before Delete.
func (r *ProjectRepo) NullifyAssets(ctx context.Context, workspaceID, projectID string) error {
	return r.d.WQ.NullifyProjectAssets(ctx, dbgen.NullifyProjectAssetsParams{
		ProjectID:   &projectID,
		WorkspaceID: workspaceID,
	})
}

func toProject(p dbgen.Project) repository.Project {
	return repository.Project{
		ID:             p.ID,
		WorkspaceID:    p.WorkspaceID,
		Name:           p.Name,
		Description:    p.Description,
		Color:          p.Color,
		CoverAssetID:   p.CoverAssetID,
		CoverVersionID: p.CoverVersionID,
		Guidelines:     p.Guidelines,
		CreatedAt:      p.CreatedAt,
		UpdatedAt:      p.UpdatedAt,
	}
}
