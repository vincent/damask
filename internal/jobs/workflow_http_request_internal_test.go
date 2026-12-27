package jobs

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb/fx"
	"damask/server/internal/webhook"
	"damask/server/internal/workflow"
)

type captureQueue struct{ jobs []dbgen.Job }

func (q *captureQueue) Register(string, queue.HandlerFunc) {}
func (q *captureQueue) Start(context.Context)              {}
func (q *captureQueue) Stop()                              {}
func (q *captureQueue) Enqueue(_ context.Context, ws, jobType, payload string) (dbgen.Job, error) {
	j := dbgen.Job{ID: "job_1", WorkspaceID: ws, Type: jobType, Payload: payload}
	q.jobs = append(q.jobs, j)
	return j, nil
}

// newHTTPRequestJobEnv runs a manual-trigger → http_request workflow against
// target and returns the queued delivery job plus the server to process it.
func newHTTPRequestJobEnv(t *testing.T, target string) (*JobServer, dbgen.Job, repository.WorkflowRunRepository) {
	t.Helper()
	js, job, runs, _ := newHTTPRequestJobEnvWF(t, target)
	return js, job, runs
}

func newHTTPRequestJobEnvWF(
	t *testing.T,
	target string,
) (*JobServer, dbgen.Job, repository.WorkflowRunRepository, repository.WorkflowRepository) {
	t.Helper()
	graph := `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"` + target + `","secret":"s3cret"}}],` +
		`"edges":[{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"}]}`
	d := newWorkflowJobDB(t)
	workflows, runs := reposqlc.NewWorkflowRepo(d), reposqlc.NewWorkflowRunRepo(d)
	fx.Workflow(t, d, fx.WorkflowOpts{ID: "wf_1", WorkspaceID: "ws_1", Graph: graph})
	fx.WorkflowRun(t, d, fx.WorkflowRunOpts{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", TriggerData: `{"asset_id":"a1"}`,
	})
	q := &captureQueue{}
	exec := workflow.NewExecutor(workflow.Deps{Workflows: workflows, Runs: runs, Queue: q})
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatal(err)
	}
	if len(q.jobs) != 1 {
		t.Fatalf("expected one queued job, got %d", len(q.jobs))
	}
	js := &JobServer{workflowExec: exec, webhookClient: webhook.NewClient(webhook.Options{AllowPrivate: true})}
	return js, q.jobs[0], runs, workflows
}

func statusServer(t *testing.T, status int, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Header.Get(webhook.HeaderSignature) == "" {
			t.Error("request not signed")
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runStatus(t *testing.T, runs repository.WorkflowRunRepository) string {
	t.Helper()
	run, err := runs.GetByID(context.Background(), "run_1")
	if err != nil {
		t.Fatal(err)
	}
	return run.Status
}

func httpStepStatus(t *testing.T, runs repository.WorkflowRunRepository) string {
	t.Helper()
	steps, _ := runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.NodeID == "http" {
			return s.Status
		}
	}
	t.Fatal("http step missing")
	return ""
}

func TestJobWorkflowHTTPRequest_TransientFailureLeavesRetryToQueue(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusServiceUnavailable, &hits)
	js, job, runs := newHTTPRequestJobEnv(t, srv.URL)
	job.Attempts = 1

	err := js.jobWorkflowHTTPRequest(context.Background(), job)
	if err == nil || queue.IsPermanent(err) {
		t.Fatalf("expected retryable error, got %v", err)
	}
	if httpStepStatus(t, runs) == "failed" {
		t.Fatal("step must not be failed while retries remain")
	}
}

func TestJobWorkflowHTTPRequest_LastAttemptSettlesFailure(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusInternalServerError, &hits)
	js, job, runs := newHTTPRequestJobEnv(t, srv.URL)
	job.Attempts = queue.MaxAttemptsFor(queue.JobTypeWorkflowHTTPRequest)

	err := js.jobWorkflowHTTPRequest(context.Background(), job)
	if !queue.IsPermanent(err) {
		t.Fatalf("expected permanent error on last attempt, got %v", err)
	}
	if got := runStatus(t, runs); got != "failed" {
		t.Fatalf("run status = %q, want failed", got)
	}
	if got := httpStepStatus(t, runs); got != "failed" {
		t.Fatalf("step status = %q, want failed", got)
	}
}

func TestJobWorkflowHTTPRequest_ClientErrorIsNotRetried(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusBadRequest, &hits)
	js, job, runs := newHTTPRequestJobEnv(t, srv.URL)
	job.Attempts = 1

	err := js.jobWorkflowHTTPRequest(context.Background(), job)
	if !queue.IsPermanent(err) || !strings.Contains(err.Error(), "400") {
		t.Fatalf("expected permanent 400 error, got %v", err)
	}
	if got := runStatus(t, runs); got != "failed" {
		t.Fatalf("run status = %q, want failed", got)
	}
}

func TestJobWorkflowHTTPRequest_SuccessCompletesRun(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusOK, &hits)
	js, job, runs := newHTTPRequestJobEnv(t, srv.URL)
	job.Attempts = 1

	if err := js.jobWorkflowHTTPRequest(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected one delivery, got %d", hits.Load())
	}
	if got := runStatus(t, runs); got != "completed" {
		t.Fatalf("run status = %q", got)
	}
	if got := httpStepStatus(t, runs); got != "completed" {
		t.Fatalf("step status = %q", got)
	}
}

func TestJobWorkflowHTTPRequest_NodeRemovedSettlesTheRun(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusOK, &hits)
	js, job, runs, workflows := newHTTPRequestJobEnvWF(t, srv.URL)
	job.Attempts = 1
	if got := runStatus(t, runs); got != "running" {
		t.Fatalf("precondition: paused run status = %q", got)
	}

	// An editor removes the http node (the run survives).
	noHTTP := `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}}],"edges":[]}`
	if _, err := workflows.Update(context.Background(), repository.UpdateWorkflowParams{
		ID: "wf_1", WorkspaceID: "ws_1", Graph: &noHTTP,
	}); err != nil {
		t.Fatalf("remove http node: %v", err)
	}

	err := js.jobWorkflowHTTPRequest(context.Background(), job)
	if !queue.IsPermanent(err) {
		t.Fatalf("expected a permanent job error, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("no request may be sent once the node is gone")
	}
	if got := runStatus(t, runs); got != "failed" {
		t.Fatalf("run status = %q, want failed (delivery never happened)", got)
	}
	if got := httpStepStatus(t, runs); got != "failed" {
		t.Fatalf("step status = %q, want failed", got)
	}
}

func TestJobWorkflowHTTPRequest_WorkflowDeletedIsPermanentNoop(t *testing.T) {
	var hits atomic.Int32
	srv := statusServer(t, http.StatusOK, &hits)
	js, job, _, workflows := newHTTPRequestJobEnvWF(t, srv.URL)
	job.Attempts = 1
	if err := workflows.Delete(context.Background(), "ws_1", "wf_1"); err != nil {
		t.Fatal(err)
	}
	if err := js.jobWorkflowHTTPRequest(context.Background(), job); !queue.IsPermanent(err) {
		t.Fatalf("expected a permanent error, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatal("no request may be sent for a deleted workflow")
	}
}

// failingStepRuns fails the step write that records a settled outcome.
type failingStepRuns struct {
	repository.WorkflowRunRepository

	err error
}

func (f failingStepRuns) SettleStep(context.Context, string, string, *string, *string) (bool, error) {
	return false, f.err
}

// breakSettlement makes the job server's executor unable to save outcomes.
func breakSettlement(js *JobServer, workflows repository.WorkflowRepository, runs repository.WorkflowRunRepository) {
	js.workflowExec = workflow.NewExecutor(workflow.Deps{
		Workflows: workflows,
		Runs:      failingStepRuns{WorkflowRunRepository: runs, err: errors.New("database is locked")},
		Queue:     &captureQueue{},
	})
}

func TestJobWorkflowHTTPRequest_SettlementFailureIsNotReportedAsSuccess(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
	}{
		"delivered": {http.StatusOK},
		"rejected":  {http.StatusBadRequest},
	} {
		t.Run(name, func(t *testing.T) {
			var hits atomic.Int32
			srv := statusServer(t, tc.status, &hits)
			js, job, runs, workflows := newHTTPRequestJobEnvWF(t, srv.URL)
			breakSettlement(js, workflows, runs)

			job.Attempts = 1
			err := js.jobWorkflowHTTPRequest(context.Background(), job)
			if err == nil || queue.IsPermanent(err) || !strings.Contains(err.Error(), "database is locked") {
				t.Fatalf("expected a retryable settlement error while attempts remain, got %v", err)
			}

			job.Attempts = queue.MaxAttemptsFor(job.Type)
			err = js.jobWorkflowHTTPRequest(context.Background(), job)
			if !queue.IsPermanent(err) || !strings.Contains(err.Error(), "database is locked") {
				t.Fatalf("expected a permanent settlement error on the last attempt, got %v", err)
			}
		})
	}
}

func TestJobWorkflowHTTPRequest_DownstreamRunFailureDoesNotRetryDelivery(t *testing.T) {
	// A delivered request whose run then fails is a recorded outcome, not a
	// settlement failure: the job must not ask the queue to send it again.
	var hits atomic.Int32
	srv := statusServer(t, http.StatusOK, &hits)
	js, job, _, _ := newHTTPRequestJobEnvWF(t, srv.URL)
	job.Attempts = 1
	if err := js.jobWorkflowHTTPRequest(context.Background(), job); err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected a single delivery, got %d", hits.Load())
	}
}
