package reposqlc_test

import (
	"errors"
	"testing"

	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
)

func TestWorkflowRunSetFinal_OnlyIfStatusIn(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.Writer.ExecContext(t.Context(), `
		INSERT INTO workspaces (id, name) VALUES ('w', 'Test');
		INSERT INTO users (id, email, password_hash, name) VALUES ('u', 'u@example.com', 'x', 'U');
		INSERT INTO workflows (id, workspace_id, name, trigger_type, graph, created_by)
			VALUES ('wf', 'w', 'WF', 'trigger.manual', '{}', 'u');
		INSERT INTO workflow_runs (id, workflow_id, workspace_id, status) VALUES ('run', 'wf', 'w', 'running');
	`)
	if err != nil {
		t.Fatal(err)
	}
	repo := reposqlc.NewWorkflowRunRepo(d)
	msg := "delivery failed"
	status := func() string {
		run, getErr := repo.GetByID(t.Context(), "run")
		if getErr != nil {
			t.Fatal(getErr)
		}
		return run.Status
	}

	// A failure is stored over a provisionally completed run.
	if err = repo.SetFinal(t.Context(), repository.SetWorkflowRunFinalParams{
		ID: "run", Status: "completed", Context: "{}", OnlyIfStatusIn: []string{"pending", "running"},
	}); err != nil || status() != "completed" {
		t.Fatalf("guarded write over running: status=%q err=%v", status(), err)
	}
	if err = repo.SetFinal(t.Context(), repository.SetWorkflowRunFinalParams{
		ID: "run", Status: "failed", Context: "{}", Error: &msg,
	}); err != nil || status() != "failed" {
		t.Fatalf("unconditional failure: status=%q err=%v", status(), err)
	}

	// A completion guarded against "failed" must be skipped and say so.
	if err = repo.SetFinal(t.Context(), repository.SetWorkflowRunFinalParams{
		ID: "run", Status: "completed", Context: "{}", OnlyIfStatusIn: []string{"pending", "running", "completed"},
	}); !errors.Is(err, repository.ErrRunAlreadyFinal) {
		t.Fatalf("a skipped conditional write must return ErrRunAlreadyFinal, got %v", err)
	}
	run, _ := repo.GetByID(t.Context(), "run")
	if run.Status != "failed" || run.Error == nil || *run.Error != msg {
		t.Fatalf("failed run was overwritten: status=%q error=%v", run.Status, run.Error)
	}

	// Unconditional writes to a missing run still report not-found.
	missing := repository.SetWorkflowRunFinalParams{ID: "missing", Status: "failed"}
	if err = repo.SetFinal(t.Context(), missing); err == nil {
		t.Fatal("expected not-found for a missing run")
	}
}

func TestWorkflowRunSettleStep_OnlyTheFirstCallWins(t *testing.T) {
	d, err := db.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	_, err = d.Writer.ExecContext(t.Context(), `
		INSERT INTO workspaces (id, name) VALUES ('w', 'Test');
		INSERT INTO users (id, email, password_hash, name) VALUES ('u', 'u@example.com', 'x', 'U');
		INSERT INTO workflows (id, workspace_id, name, trigger_type, graph, created_by)
			VALUES ('wf', 'w', 'WF', 'trigger.manual', '{}', 'u');
		INSERT INTO workflow_runs (id, workflow_id, workspace_id, status) VALUES ('run', 'wf', 'w', 'running');
		INSERT INTO workflow_run_steps (id, run_id, node_id, node_type, status)
			VALUES ('step', 'run', 'n', 'action.http_request', 'running');
	`)
	if err != nil {
		t.Fatal(err)
	}
	repo := reposqlc.NewWorkflowRunRepo(d)
	out := `{"ok":true}`
	msg := "late failure"

	won, err := repo.SettleStep(t.Context(), "step", "completed", &out, nil)
	if err != nil || !won {
		t.Fatalf("first settle: won=%v err=%v", won, err)
	}
	won, err = repo.SettleStep(t.Context(), "step", "failed", nil, &msg)
	if err != nil || won {
		t.Fatalf("second settle must lose without error: won=%v err=%v", won, err)
	}
	steps, _ := repo.ListSteps(t.Context(), "run")
	if len(steps) != 1 || steps[0].Status != "completed" || steps[0].Error != nil ||
		steps[0].OutputCtx == nil || *steps[0].OutputCtx != out {
		t.Fatalf("step was rewritten by the losing call: %+v", steps)
	}
	if _, err = repo.SettleStep(t.Context(), "missing", "failed", nil, &msg); err == nil {
		t.Fatal("expected not-found for a missing step")
	}
}
