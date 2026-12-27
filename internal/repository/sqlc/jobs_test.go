package reposqlc_test

import (
	"errors"
	"testing"

	"damask/server/internal/apperr"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb"
	"damask/server/internal/testdb/fx"
)

func TestJobRepoStatus(t *testing.T) {
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_2"})
	_, err := d.Writer.ExecContext(t.Context(), `
		INSERT INTO jobs (id, workspace_id, type, payload, status, error)
		VALUES ('job_ok', 'ws_1', 'x', '{}', 'done', NULL),
		       ('job_failed', 'ws_1', 'x', '{}', 'failed', 'boom')`)
	if err != nil {
		t.Fatal(err)
	}
	repo := reposqlc.NewJobRepo(d)

	status, msg, err := repo.Status(t.Context(), "ws_1", "job_ok")
	if err != nil || status != "done" || msg != "" {
		t.Fatalf("job_ok: status=%q msg=%q err=%v", status, msg, err)
	}
	status, msg, err = repo.Status(t.Context(), "ws_1", "job_failed")
	if err != nil || status != "failed" || msg != "boom" {
		t.Fatalf("job_failed: status=%q msg=%q err=%v", status, msg, err)
	}
	if _, _, err = repo.Status(t.Context(), "ws_2", "job_ok"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("other workspace: got %v, want ErrNotFound", err)
	}
	if _, _, err = repo.Status(t.Context(), "ws_1", "nope"); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("missing job: got %v, want ErrNotFound", err)
	}
}
