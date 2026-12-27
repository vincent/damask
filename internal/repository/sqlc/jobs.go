package reposqlc

import (
	"context"
	"database/sql"
	"errors"

	"damask/server/internal/apperr"
	"damask/server/internal/db"
)

// JobRepo is read access to background job state for callers outside the
// queue and job-handler packages.
type JobRepo struct {
	d *db.DB
}

// NewJobRepo returns a JobRepo over d.
func NewJobRepo(d *db.DB) *JobRepo {
	return &JobRepo{d: d}
}

// Status returns the status and last error message (empty when none) of a
// job. A job that does not exist, or that belongs to another workspace, is
// reported as [apperr.ErrNotFound].
func (r *JobRepo) Status(ctx context.Context, workspaceID, jobID string) (status, errMsg string, err error) {
	job, err := r.d.RQ.GetJobByID(ctx, jobID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", apperr.ErrNotFound
		}
		return "", "", err
	}
	if job.WorkspaceID != workspaceID {
		return "", "", apperr.ErrNotFound
	}
	if job.Error != nil {
		errMsg = *job.Error
	}
	return job.Status, errMsg, nil
}
