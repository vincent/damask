package jobs

import (
	"context"
	"errors"
	"testing"

	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/workflow"
)

// newWorkflowJobDB returns a real test database holding workspace ws_1 and
// user usr_1, which the workflow job tests refer to by ID.
func newWorkflowJobDB(t *testing.T) *db.DB {
	t.Helper()
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.User(t, d, fx.UserOpts{ID: "usr_1"})
	return d
}

// TestFailContinuation_OnlyOnFinalAttempt checks that a paused workflow run
// survives retryable job failures and is failed only once the queue gives up.
func TestFailContinuation_OnlyOnFinalAttempt(t *testing.T) {
	ctx := context.Background()
	d := newWorkflowJobDB(t)
	workflows, runs := reposqlc.NewWorkflowRepo(d), reposqlc.NewWorkflowRunRepo(d)
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow",
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		Status: "running", TriggerData: `{}`, Context: `{}`,
	})
	js := &JobServer{workflowExec: workflow.NewExecutor(workflow.Deps{Workflows: workflows, Runs: runs})}
	cont := &workflow.NodeContinuation{
		RunID: "run_1", NodeID: "next", WorkflowID: "wf_1", WorkspaceID: "ws_1", ContextJSON: `{}`,
	}
	cause := errors.New("tesseract crashed")

	status := func() string {
		t.Helper()
		run, err := runs.GetByID(ctx, "run_1")
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		return run.Status
	}

	js.failContinuation(ctx, dbgen.Job{Type: queue.JobTypeOCRTextTrack, Attempts: 1}, cont, cause)
	if got := status(); got != "running" {
		t.Fatalf("retryable attempt must leave the run running, got %q", got)
	}

	last := queue.MaxAttemptsFor(queue.JobTypeOCRTextTrack)
	js.failContinuation(ctx, dbgen.Job{Type: queue.JobTypeOCRTextTrack, Attempts: last}, cont, cause)
	if got := status(); got != "failed" {
		t.Fatalf("final attempt must fail the run, got %q", got)
	}
}

func TestFailContinuation_PermanentErrorFailsImmediately(t *testing.T) {
	ctx := context.Background()
	d := newWorkflowJobDB(t)
	workflows, runs := reposqlc.NewWorkflowRepo(d), reposqlc.NewWorkflowRunRepo(d)
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow",
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		Status: "running", TriggerData: `{}`, Context: `{}`,
	})
	js := &JobServer{workflowExec: workflow.NewExecutor(workflow.Deps{Workflows: workflows, Runs: runs})}
	cont := &workflow.NodeContinuation{
		RunID: "run_1", NodeID: "next", WorkflowID: "wf_1", WorkspaceID: "ws_1", ContextJSON: `{}`,
	}

	js.failContinuation(ctx, dbgen.Job{Type: queue.JobTypeOCRTextTrack, Attempts: 1}, cont,
		queue.Permanent(errors.New("bad payload")))
	run, _ := runs.GetByID(ctx, "run_1")
	if run.Status != "failed" {
		t.Fatalf("permanent error must fail the run, got %q", run.Status)
	}
}

// A job that failed by hitting its handler timeout must still fail its run:
// the terminal write cannot reuse the expired job context (the SQL driver
// rejects writes on a done context, so this runs against the real repository).
func TestFailContinuation_SettlesRunAfterJobContextExpired(t *testing.T) {
	d := newWorkflowJobDB(t)
	workflows, runs := reposqlc.NewWorkflowRepo(d), reposqlc.NewWorkflowRunRepo(d)
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow",
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", Status: "running",
	})
	js := &JobServer{workflowExec: workflow.NewExecutor(workflow.Deps{
		Workflows: workflows, Runs: runs,
	})}
	cont := &workflow.NodeContinuation{
		RunID: "run_1", NodeID: "next", WorkflowID: "wf_1", WorkspaceID: "ws_1", ContextJSON: `{}`,
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	cancel() // the handler timed out
	js.failContinuation(jobCtx, dbgen.Job{Type: queue.JobTypeOCRTextTrack, Attempts: 1}, cont,
		queue.Permanent(context.DeadlineExceeded))

	run, _ := runs.GetByID(context.Background(), "run_1")
	if run.Status != "failed" {
		t.Fatalf("run must be failed despite the expired job context, got %q", run.Status)
	}
}
