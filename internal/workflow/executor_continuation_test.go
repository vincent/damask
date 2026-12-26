package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"damask/server/internal/repository"
	"damask/server/internal/repository/memory"
	"damask/server/internal/webhook"
)

// pauseNode mimics an async node (OCR, AI description, auto-tag, variant)
// that has queued a job and hands off via portContinued.
type pauseNode struct{}

func (pauseNode) Schema() NodeSchema {
	return NodeSchema{
		Type:     "action.pause_test",
		Label:    "Pause",
		Category: "action",
		Inputs:   []Port{{ID: "in", Label: "In"}},
		Outputs:  []Port{{ID: "out", Label: "Out"}},
	}
}

func (pauseNode) Execute(context.Context, *RunContext, json.RawMessage) (string, map[string]any, error) {
	return portContinued, nil, nil
}

// countNode records how many times it ran.
var countNodeRuns atomic.Int32

type countNode struct{}

func (countNode) Schema() NodeSchema {
	return NodeSchema{
		Type:     "action.count_test",
		Label:    "Count",
		Category: "action",
		Inputs:   []Port{{ID: "in", Label: "In"}},
		Outputs:  []Port{{ID: "out", Label: "Out"}},
	}
}

func (countNode) Execute(context.Context, *RunContext, json.RawMessage) (string, map[string]any, error) {
	countNodeRuns.Add(1)
	return portOut, nil, nil
}

type continuationFixture struct {
	exec    *Executor
	runs    *memory.WorkflowRunRepo
	hub     *testHub
	audit   *testAuditWriter
	mailer  *testMailer
	cont    NodeContinuation
	failure NodeContinuation
}

// newContinuationFixture builds trigger → pause → {count, fail} where count
// and fail are only reachable through a resume.
func newContinuationFixture(t *testing.T) continuationFixture {
	t.Helper()
	Register(pauseNode{}.Schema(), func(Deps) Node { return pauseNode{} })
	Register(countNode{}.Schema(), func(Deps) Node { return countNode{} })
	Register(failingNode{}.Schema(), func(Deps) Node { return failingNode{} })
	countNodeRuns.Store(0)

	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	hub := &testHub{}
	auditWriter := &testAuditWriter{}
	mailer := &testMailer{}

	graph := `{"nodes":[
		{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},
		{"id":"pause","type":"action.pause_test","config":{},"position":{"x":1,"y":1}},
		{"id":"count","type":"action.count_test","config":{},"position":{"x":2,"y":2}},
		{"id":"fail","type":"action.fail_test","config":{},"position":{"x":3,"y":3}}
	],"edges":[{"from_node":"trigger","from_port":"out","to_node":"pause","to_port":"in"}]}`

	workflows.Seed(repository.Workflow{
		ID:                   "wf_1",
		WorkspaceID:          "ws_1",
		Name:                 "Async Workflow",
		Enabled:              true,
		TriggerType:          "trigger.manual",
		Graph:                graph,
		NotifyOnFailureEmail: "ops@example.com",
		CreatedBy:            "usr_1",
	})
	_, _ = runs.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID:          "run_1",
		WorkflowID:  "wf_1",
		WorkspaceID: "ws_1",
		Status:      WorkflowRunStatusPending,
		TriggerData: `{"asset_id":"asset_1"}`,
		Context:     `{}`,
	})

	exec := NewExecutor(Deps{
		Workflows: workflows,
		Runs:      runs,
		Hub:       hub,
		Audit:     auditWriter,
		Mailer:    mailer,
	})
	base := NodeContinuation{
		RunID:       "run_1",
		WorkflowID:  "wf_1",
		WorkspaceID: "ws_1",
		ContextJSON: `{"asset_id":"asset_1"}`,
	}
	cont, failure := base, base
	cont.NodeID = "count"
	failure.NodeID = "fail"
	return continuationFixture{
		exec: exec, runs: runs, hub: hub, audit: auditWriter, mailer: mailer,
		cont: cont, failure: failure,
	}
}

func (f continuationFixture) status(t *testing.T) string {
	t.Helper()
	run, err := f.runs.GetByID(context.Background(), "run_1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return run.Status
}

func (f continuationFixture) runFailedEvents() int {
	n := 0
	for _, ev := range f.hub.published {
		if ev.Type == "workflow_run_failed" {
			n++
		}
	}
	return n
}

func TestExecutorRun_PausedRunStaysRunning(t *testing.T) {
	f := newContinuationFixture(t)
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := f.status(t); got != workflowRunStatusRunning {
		t.Fatalf("expected paused run to stay running, got %q", got)
	}
	if f.runFailedEvents() != 0 {
		t.Fatalf("unexpected failure events: %+v", f.hub.published)
	}
}

func TestExecutorResumeAt_CompletesPausedRun(t *testing.T) {
	f := newContinuationFixture(t)
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := f.exec.ResumeAt(context.Background(), f.cont, map[string]any{"track_id": "trk_1"}); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if got := f.status(t); got != workflowRunStatusCompleted {
		t.Fatalf("expected completed after resume, got %q", got)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("expected resumed node to run once, ran %d", countNodeRuns.Load())
	}
}

func TestExecutorResumeAt_DownstreamFailureFailsRun(t *testing.T) {
	f := newContinuationFixture(t)
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	err := f.exec.ResumeAt(context.Background(), f.failure, nil)
	if err == nil || err.Error() != "boom" {
		t.Fatalf("expected boom, got %v", err)
	}
	if got := f.status(t); got != workflowRunStatusFailed {
		t.Fatalf("expected failed after downstream failure, got %q", got)
	}
	if f.runFailedEvents() != 1 {
		t.Fatalf("expected one failure event, got %+v", f.hub.published)
	}
	if len(f.audit.assetEvents) != 1 || f.mailer.errMsg != "boom" {
		t.Fatalf("expected failure audit + email, got %+v / %+v", f.audit.assetEvents, f.mailer)
	}
}

func TestExecutorResumeAt_SkipsFinalizedRun(t *testing.T) {
	f := newContinuationFixture(t)
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if err := f.exec.ResumeAt(context.Background(), f.cont, nil); err != nil {
		t.Fatalf("first ResumeAt: %v", err)
	}
	// Duplicate delivery of the same job must not re-run downstream nodes.
	if err := f.exec.ResumeAt(context.Background(), f.cont, nil); err != nil {
		t.Fatalf("second ResumeAt: %v", err)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("expected resumed node to run once, ran %d", countNodeRuns.Load())
	}
}

func TestExecutorFailAt_FailsPausedRun(t *testing.T) {
	f := newContinuationFixture(t)
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	cause := errors.New("ocr permanently failed")
	if err := f.exec.FailAt(context.Background(), f.cont, cause); !errors.Is(err, cause) {
		t.Fatalf("expected cause, got %v", err)
	}
	if got := f.status(t); got != workflowRunStatusFailed {
		t.Fatalf("expected failed, got %q", got)
	}
	if f.runFailedEvents() != 1 || f.mailer.errMsg != "ocr permanently failed" {
		t.Fatalf("expected failure event + email, got %+v / %+v", f.hub.published, f.mailer)
	}
	// A late resume after the failure must not run downstream nodes.
	if err := f.exec.ResumeAt(context.Background(), f.cont, nil); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if countNodeRuns.Load() != 0 {
		t.Fatalf("expected no downstream execution after failure, ran %d", countNodeRuns.Load())
	}
}

// TestSettleHTTPRequest_DownstreamAsyncNodeKeepsRunRunning covers an
// http_request whose successor is itself async: settling the request must
// hand the run over to that node's job instead of completing it.
func TestSettleHTTPRequest_DownstreamAsyncNodeKeepsRunRunning(t *testing.T) {
	Register(pauseNode{}.Schema(), func(Deps) Node { return pauseNode{} })
	Register(countNode{}.Schema(), func(Deps) Node { return countNode{} })
	countNodeRuns.Store(0)
	ctx := context.Background()

	graph := `{"nodes":[` +
		`{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"https://hooks.example.com"}},` +
		`{"id":"pause","type":"action.pause_test","config":{}},` +
		`{"id":"count","type":"action.count_test","config":{}}],` +
		`"edges":[` +
		`{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"},` +
		`{"from_node":"http","from_port":"out","to_node":"pause","to_port":"in"}]}`
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "Hook then OCR", Enabled: true,
		TriggerType: "trigger.manual", Graph: graph, CreatedBy: "usr_1",
	})
	_, _ = runs.Create(ctx, repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", Status: WorkflowRunStatusPending,
		TriggerData: `{"asset_id":"asset_1"}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	status := func() string {
		t.Helper()
		run, err := runs.GetByID(ctx, "run_1")
		if err != nil {
			t.Fatalf("GetByID: %v", err)
		}
		return run.Status
	}

	if err := exec.Run(ctx, "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := status(); got != workflowRunStatusRunning {
		t.Fatalf("run paused on http_request must be running, got %q", got)
	}
	env := httpFlowEnv{queue: q}
	p := env.payload(t)

	// The request succeeds; its successor queues another async job.
	if err := exec.SettleHTTPRequest(ctx, p.Continuation, &webhook.Response{Status: 200}, nil); err != nil {
		t.Fatalf("SettleHTTPRequest: %v", err)
	}
	if got := status(); got != workflowRunStatusRunning {
		t.Fatalf("run paused on the downstream async node must stay running, got %q", got)
	}

	// That job finishes and resumes the run, which then completes.
	cont := NodeContinuation{
		RunID: "run_1", NodeID: "count", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		ContextJSON: `{"asset_id":"asset_1"}`,
	}
	if err := exec.ResumeAt(ctx, cont, nil); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if got := status(); got != workflowRunStatusCompleted {
		t.Fatalf("expected completed after the downstream job resumed, got %q", got)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("expected resumed node to run once, ran %d", countNodeRuns.Load())
	}
}
