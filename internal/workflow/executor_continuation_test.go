package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"

	"damask/server/internal/db"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/webhook"
)

// pauseNode mimics an async node (OCR, AI description, auto-tag, variant)
// that has queued a job and hands off via portContinued, leaving its step
// for the job to settle.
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

func (pauseNode) DefersStepCompletion() bool { return true }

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

func registerContinuationNodes() {
	Register(pauseNode{}.Schema(), func(Deps) Node { return pauseNode{} })
	Register(countNode{}.Schema(), func(Deps) Node { return countNode{} })
	Register(failingNode{}.Schema(), func(Deps) Node { return failingNode{} })
	countNodeRuns.Store(0)
}

type continuationFixture struct {
	exec   *Executor
	runs   repository.WorkflowRunRepository
	hub    *testHub
	audit  *testAuditWriter
	mailer *testMailer
}

// newContinuationFixture seeds run_1 of a workflow with the given graph
// (count and fail nodes are typically reachable only through a resume).
func newContinuationFixture(t *testing.T, graph string) continuationFixture {
	t.Helper()
	registerContinuationNodes()

	d := newWorkflowDB(t)
	workflows, runs := reposqlc.NewWorkflowRepo(d), reposqlc.NewWorkflowRunRepo(d)
	hub := &testHub{}
	auditWriter := &testAuditWriter{}
	mailer := &testMailer{}
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID:                   "wf_1",
		WorkspaceID:          "ws_1",
		Name:                 "Async Workflow",
		TriggerType:          "trigger.manual",
		Graph:                graph,
		NotifyOnFailureEmail: "ops@example.com",
		CreatedBy:            "usr_1",
	})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID:          "run_1",
		WorkflowID:  "wf_1",
		WorkspaceID: "ws_1",
		Status:      WorkflowRunStatusPending,
		TriggerData: `{"asset_id":"asset_1"}`,
		Context:     `{}`,
	})
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Hub: hub, Audit: auditWriter, Mailer: mailer})
	return continuationFixture{exec: exec, runs: runs, hub: hub, audit: auditWriter, mailer: mailer}
}

// trigger → pause; count and fail are resume targets.
const singlePauseGraph = `{"nodes":[
	{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},
	{"id":"pause","type":"action.pause_test","config":{},"position":{"x":1,"y":1}},
	{"id":"count","type":"action.count_test","config":{},"position":{"x":2,"y":2}},
	{"id":"fail","type":"action.fail_test","config":{},"position":{"x":3,"y":3}}
],"edges":[{"from_node":"trigger","from_port":"out","to_node":"pause","to_port":"in"}]}`

// trigger → {pause_a, pause_b}: two parallel async branches.
const parallelPauseGraph = `{"nodes":[
	{"id":"trigger","type":"trigger.manual","config":{},"position":{"x":0,"y":0}},
	{"id":"pause_a","type":"action.pause_test","config":{},"position":{"x":1,"y":1}},
	{"id":"pause_b","type":"action.pause_test","config":{},"position":{"x":1,"y":2}},
	{"id":"count","type":"action.count_test","config":{},"position":{"x":2,"y":2}},
	{"id":"fail","type":"action.fail_test","config":{},"position":{"x":3,"y":3}}
],"edges":[
	{"from_node":"trigger","from_port":"out","to_node":"pause_a","to_port":"in"},
	{"from_node":"trigger","from_port":"out","to_node":"pause_b","to_port":"in"}
]}`

func (f continuationFixture) run(t *testing.T) {
	t.Helper()
	if err := f.exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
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

// cont builds the continuation the job of async node pausedNode would carry,
// resuming at target.
func (f continuationFixture) cont(t *testing.T, pausedNode, target string) NodeContinuation {
	t.Helper()
	return NodeContinuation{
		RunID:       "run_1",
		NodeID:      target,
		WorkflowID:  "wf_1",
		WorkspaceID: "ws_1",
		ContextJSON: `{"asset_id":"asset_1"}`,
		StepID:      stepIDOf(t, f.runs, pausedNode),
	}
}

func stepIDOf(t *testing.T, runs repository.WorkflowRunRepository, nodeID string) string {
	t.Helper()
	steps, err := runs.ListSteps(context.Background(), "run_1")
	if err != nil {
		t.Fatalf("ListSteps: %v", err)
	}
	for _, s := range steps {
		if s.NodeID == nodeID {
			return s.ID
		}
	}
	t.Fatalf("no step for node %q", nodeID)
	return ""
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
	f := newContinuationFixture(t, singlePauseGraph)
	f.run(t)
	if got := f.status(t); got != workflowRunStatusRunning {
		t.Fatalf("expected paused run to stay running, got %q", got)
	}
	steps, _ := f.runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.NodeID == "pause" && s.Status != workflowRunStatusRunning {
			t.Fatalf("async step must stay running until its job settles it, got %q", s.Status)
		}
	}
	if f.runFailedEvents() != 0 {
		t.Fatalf("unexpected failure events: %+v", f.hub.published)
	}
}

func TestExecutorResumeAt_CompletesPausedRun(t *testing.T) {
	f := newContinuationFixture(t, singlePauseGraph)
	f.run(t)
	if err := f.exec.ResumeAt(context.Background(), f.cont(t, "pause", "count"), nil); err != nil {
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
	f := newContinuationFixture(t, singlePauseGraph)
	f.run(t)
	err := f.exec.ResumeAt(context.Background(), f.cont(t, "pause", "fail"), nil)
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

func TestExecutorResumeAt_DuplicateDeliveryDoesNotRerun(t *testing.T) {
	f := newContinuationFixture(t, singlePauseGraph)
	f.run(t)
	cont := f.cont(t, "pause", "count")
	if err := f.exec.ResumeAt(context.Background(), cont, nil); err != nil {
		t.Fatalf("first ResumeAt: %v", err)
	}
	if err := f.exec.ResumeAt(context.Background(), cont, nil); err != nil {
		t.Fatalf("second ResumeAt: %v", err)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("expected resumed node to run once, ran %d", countNodeRuns.Load())
	}
}

// A job queued by the previous executor carries no StepID and finds its run
// provisionally "completed"; its successors must still run.
func TestExecutorResumeAt_LegacyContinuationOnCompletedRunStillRuns(t *testing.T) {
	f := newContinuationFixture(t, singlePauseGraph)
	if err := f.runs.SetFinal(context.Background(), repository.SetWorkflowRunFinalParams{
		ID: "run_1", Status: workflowRunStatusCompleted, Context: `{}`, CompletedAt: nowPtr(),
	}); err != nil {
		t.Fatal(err)
	}
	legacy := NodeContinuation{
		RunID: "run_1", NodeID: "count", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		ContextJSON: `{"asset_id":"asset_1"}`,
	}
	if err := f.exec.ResumeAt(context.Background(), legacy, nil); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("legacy continuation must execute its successors, ran %d", countNodeRuns.Load())
	}
	if got := f.status(t); got != workflowRunStatusCompleted {
		t.Fatalf("expected completed, got %q", got)
	}
}

func TestExecutorResumeAt_ParallelBranchesCompleteOnlyAfterLast(t *testing.T) {
	f := newContinuationFixture(t, parallelPauseGraph)
	f.run(t)
	contA := f.cont(t, "pause_a", "count")
	contB := f.cont(t, "pause_b", "count")

	if err := f.exec.ResumeAt(context.Background(), contA, nil); err != nil {
		t.Fatalf("ResumeAt A: %v", err)
	}
	if got := f.status(t); got != workflowRunStatusRunning {
		t.Fatalf("run must stay running while branch B is outstanding, got %q", got)
	}
	if err := f.exec.ResumeAt(context.Background(), contB, nil); err != nil {
		t.Fatalf("ResumeAt B: %v", err)
	}
	if got := f.status(t); got != workflowRunStatusCompleted {
		t.Fatalf("expected completed after the last branch, got %q", got)
	}
	if countNodeRuns.Load() != 2 {
		t.Fatalf("each branch must run its successors, ran %d", countNodeRuns.Load())
	}
}

func TestExecutorFailAt_FailsPausedRun(t *testing.T) {
	f := newContinuationFixture(t, singlePauseGraph)
	f.run(t)
	cont := f.cont(t, "pause", "count")
	cause := errors.New("ocr permanently failed")
	if err := f.exec.FailAt(context.Background(), cont, cause); !errors.Is(err, cause) {
		t.Fatalf("expected cause, got %v", err)
	}
	if got := f.status(t); got != workflowRunStatusFailed {
		t.Fatalf("expected failed, got %q", got)
	}
	if f.runFailedEvents() != 1 || f.mailer.errMsg != "ocr permanently failed" {
		t.Fatalf("expected failure event + email, got %+v / %+v", f.hub.published, f.mailer)
	}
	// A late resume after the failure must not run downstream nodes.
	if err := f.exec.ResumeAt(context.Background(), cont, nil); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if countNodeRuns.Load() != 0 {
		t.Fatalf("expected no downstream execution after failure, ran %d", countNodeRuns.Load())
	}
}

// A branch failing after a sibling already recorded a failure must not
// report a second, contradictory failure.
func TestExecutorFailAt_SkippedWriteIsNotReported(t *testing.T) {
	f := newContinuationFixture(t, parallelPauseGraph)
	f.run(t)
	if err := f.exec.FailAt(context.Background(), f.cont(t, "pause_a", "count"), errors.New("a failed")); err == nil {
		t.Fatal("expected cause")
	}
	_ = f.exec.FailAt(context.Background(), f.cont(t, "pause_b", "count"), errors.New("b failed"))
	if f.runFailedEvents() != 1 || len(f.audit.assetEvents) != 1 || f.mailer.errMsg != "a failed" {
		t.Fatalf("expected exactly the first failure to be reported, got %+v / %+v / %+v",
			f.hub.published, f.audit.assetEvents, f.mailer)
	}
}

// trigger → http → <downstream>.
func newHTTPDownstreamFlow(
	t *testing.T, d *db.DB, downstreamType string, runs repository.WorkflowRunRepository,
) (
	*Executor, *recordingQueue,
) {
	t.Helper()
	registerContinuationNodes()
	graph := `{"nodes":[` +
		`{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"https://hooks.example.com"}},` +
		`{"id":"next","type":"` + downstreamType + `","config":{}},` +
		`{"id":"count","type":"action.count_test","config":{}}],` +
		`"edges":[` +
		`{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"},` +
		`{"from_node":"http","from_port":"out","to_node":"next","to_port":"in"}]}`
	workflows := reposqlc.NewWorkflowRepo(d)
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "Hook flow",
		TriggerType: "trigger.manual", Graph: graph, CreatedBy: "usr_1",
	})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", Status: WorkflowRunStatusPending,
		TriggerData: `{"asset_id":"asset_1"}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return exec, q
}

func runStatusOf(t *testing.T, runs repository.WorkflowRunRepository) string {
	t.Helper()
	run, err := runs.GetByID(context.Background(), "run_1")
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	return run.Status
}

// TestSettleHTTPRequest_DownstreamAsyncNodeKeepsRunRunning covers an
// http_request whose successor is itself async: settling the request must
// hand the run over to that node's job instead of completing it.
func TestSettleHTTPRequest_DownstreamAsyncNodeKeepsRunRunning(t *testing.T) {
	ctx := context.Background()
	d := newWorkflowDB(t)
	runs := reposqlc.NewWorkflowRunRepo(d)
	exec, q := newHTTPDownstreamFlow(t, d, "action.pause_test", runs)
	if got := runStatusOf(t, runs); got != workflowRunStatusRunning {
		t.Fatalf("run paused on http_request must be running, got %q", got)
	}
	p := httpFlowEnv{queue: q}.payload(t)

	// The request succeeds; its successor queues another async job.
	if err := exec.SettleHTTPRequest(ctx, p.Continuation, &webhook.Response{Status: 200}, nil); err != nil {
		t.Fatalf("SettleHTTPRequest: %v", err)
	}
	if got := runStatusOf(t, runs); got != workflowRunStatusRunning {
		t.Fatalf("run paused on the downstream async node must stay running, got %q", got)
	}

	// That job finishes and resumes the run, which then completes.
	cont := NodeContinuation{
		RunID: "run_1", NodeID: "count", WorkflowID: "wf_1", WorkspaceID: "ws_1",
		ContextJSON: `{"asset_id":"asset_1"}`, StepID: stepIDOf(t, runs, "next"),
	}
	if err := exec.ResumeAt(ctx, cont, nil); err != nil {
		t.Fatalf("ResumeAt: %v", err)
	}
	if got := runStatusOf(t, runs); got != workflowRunStatusCompleted {
		t.Fatalf("expected completed after the downstream job resumed, got %q", got)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("expected resumed node to run once, ran %d", countNodeRuns.Load())
	}
}

// flakyFinalRuns fails the next n SetFinal calls, a failure ("database is
// locked") the real database cannot be made to produce on demand. It wraps the
// real repository.
type flakyFinalRuns struct {
	repository.WorkflowRunRepository

	failures *atomic.Int32
}

func (f flakyFinalRuns) SetFinal(ctx context.Context, p repository.SetWorkflowRunFinalParams) error {
	if f.failures.Add(-1) >= 0 {
		return errors.New("database is locked")
	}
	return f.WorkflowRunRepository.SetFinal(ctx, p)
}

// If the run result could not be saved after the step was claimed, the
// redelivered job must repair the run without re-running the successors.
func TestSettleHTTPRequest_RedeliveryRepairsUnsavedRunResult(t *testing.T) {
	ctx := context.Background()
	failures := &atomic.Int32{}
	d := newWorkflowDB(t)
	runs := flakyFinalRuns{WorkflowRunRepository: reposqlc.NewWorkflowRunRepo(d), failures: failures}
	exec, q := newHTTPDownstreamFlow(t, d, "action.count_test", runs)
	p := httpFlowEnv{queue: q}.payload(t)

	failures.Store(1)
	if err := exec.SettleHTTPRequest(ctx, p.Continuation, &webhook.Response{Status: 200}, nil); err == nil {
		t.Fatal("expected the run-result write failure to be returned for a retry")
	}
	if got := runStatusOf(t, runs); got != workflowRunStatusRunning {
		t.Fatalf("precondition: unsaved run stays running, got %q", got)
	}

	if err := exec.SettleHTTPRequest(ctx, p.Continuation, &webhook.Response{Status: 200}, nil); err != nil {
		t.Fatalf("redelivery: %v", err)
	}
	if got := runStatusOf(t, runs); got != workflowRunStatusCompleted {
		t.Fatalf("redelivery must repair the run result, got %q", got)
	}
	if countNodeRuns.Load() != 1 {
		t.Fatalf("successors must run exactly once, ran %d", countNodeRuns.Load())
	}
}
