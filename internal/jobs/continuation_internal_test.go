package jobs

import (
	"context"
	"errors"
	"testing"

	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	"damask/server/internal/repository/memory"
	"damask/server/internal/workflow"
)

// TestFailContinuation_OnlyOnFinalAttempt checks that a paused workflow run
// survives retryable job failures and is failed only once the queue gives up.
func TestFailContinuation_OnlyOnFinalAttempt(t *testing.T) {
	ctx := context.Background()
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow", Enabled: true,
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	_, _ = runs.Create(ctx, repository.CreateWorkflowRunParams{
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
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow", Enabled: true,
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	_, _ = runs.Create(ctx, repository.CreateWorkflowRunParams{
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

// ctxAwareRuns fails writes on a done context, like the SQL driver does.
type ctxAwareRuns struct {
	*memory.WorkflowRunRepo
}

func (r ctxAwareRuns) SetFinal(ctx context.Context, p repository.SetWorkflowRunFinalParams) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return r.WorkflowRunRepo.SetFinal(ctx, p)
}

// A job that failed by hitting its handler timeout must still fail its run:
// the terminal write cannot reuse the expired job context.
func TestFailContinuation_SettlesRunAfterJobContextExpired(t *testing.T) {
	workflows := memory.NewWorkflowRepo()
	mem := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "OCR flow", Enabled: true,
		TriggerType: "trigger.manual", CreatedBy: "usr_1",
		Graph: `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}}],"edges":[]}`,
	})
	_, _ = mem.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		Status: "running", TriggerData: `{}`, Context: `{}`,
	})
	js := &JobServer{workflowExec: workflow.NewExecutor(workflow.Deps{
		Workflows: workflows, Runs: ctxAwareRuns{WorkflowRunRepo: mem},
	})}
	cont := &workflow.NodeContinuation{
		RunID: "run_1", NodeID: "next", WorkflowID: "wf_1", WorkspaceID: "ws_1", ContextJSON: `{}`,
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	cancel() // the handler timed out
	js.failContinuation(jobCtx, dbgen.Job{Type: queue.JobTypeOCRTextTrack, Attempts: 1}, cont,
		queue.Permanent(context.DeadlineExceeded))

	run, _ := mem.GetByID(context.Background(), "run_1")
	if run.Status != "failed" {
		t.Fatalf("run must be failed despite the expired job context, got %q", run.Status)
	}
}
