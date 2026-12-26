package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"damask/server/internal/apperr"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/jobspec"
	"damask/server/internal/queue"
	"damask/server/internal/repository"
	"damask/server/internal/repository/memory"
	"damask/server/internal/webhook"
)

type recordingQueue struct {
	mu   sync.Mutex
	jobs []dbgen.Job
	// onEnqueue, when set, runs inside Enqueue after the job is recorded,
	// simulating a worker that picks it up immediately.
	onEnqueue func(dbgen.Job)
}

func (q *recordingQueue) Register(string, queue.HandlerFunc) {}
func (q *recordingQueue) Start(context.Context)              {}
func (q *recordingQueue) Stop()                              {}
func (q *recordingQueue) Enqueue(_ context.Context, ws, jobType, payload string) (dbgen.Job, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	j := dbgen.Job{ID: "job_" + jobType, WorkspaceID: ws, Type: jobType, Payload: payload}
	q.jobs = append(q.jobs, j)
	if q.onEnqueue != nil {
		q.onEnqueue(j)
	}
	return j, nil
}

// recordNode captures the run context it was executed with.
type recordNode struct{ seen *[]map[string]any }

const recordNodeType = "action.record_test"

func (recordNode) Schema() NodeSchema {
	return actionSchema(recordNodeType, "Record", "test", mustConfigSchema(`{}`))
}

func (n recordNode) Execute(_ context.Context, rc *RunContext, _ json.RawMessage) (string, map[string]any, error) {
	*n.seen = append(*n.seen, jsonToMap(mustJSON(rc)))
	return portOut, nil, nil
}

func TestRenderTemplate_Modes(t *testing.T) {
	data := map[string]any{
		"filename": `a "b" & c/d`,
		"size":     float64(42),
		"meta":     map[string]any{"k": "v"},
	}
	cases := []struct {
		tmpl string
		mode templateMode
		want string
	}{
		{`{"f":"{{ ctx.filename }}","n":{{ctx.size}}}`, templateModeJSON, `{"f":"a \"b\" & c/d","n":42}`},
		{`{{ ctx.meta.k }}-{{ ctx.missing }}`, templateModeText, `v-`},
		{
			`https://x/{{ ctx.filename }}?q={{ctx.filename}}`,
			templateModeURL,
			`https://x/a%20%22b%22%20%26%20c%2Fd?q=a%20%22b%22%20%26%20c%2Fd`,
		},
		{"{{ ctx.evil }}", templateModeHeader, "ab"},
	}
	data["evil"] = "a\r\nb"
	for _, c := range cases {
		if got := renderTemplate(c.tmpl, data, c.mode); got != c.want {
			t.Errorf("renderTemplate(%q) = %q, want %q", c.tmpl, got, c.want)
		}
	}
	whole := renderTemplate("{{ ctx }}", map[string]any{"a": "b"}, templateModeJSON)
	if whole != `{"a":"b"}` {
		t.Errorf("{{ ctx }} = %q", whole)
	}
}

func TestParseHTTPRequestConfig_Validation(t *testing.T) {
	bad := []string{
		`{}`,
		`{"url":"ftp://example.com"}`,
		`{"url":"https://u:p@example.com"}`,
		`{"url":"https://example.com","method":"TRACE"}`,
		`{"url":"https://example.com","headers":{"webhook-signature":"x"}}`,
		`{"url":"https://example.com","timeout_seconds":500}`,
	}
	for _, raw := range bad {
		if _, err := parseHTTPRequestConfig(json.RawMessage(raw)); err == nil {
			t.Errorf("expected error for %s", raw)
		}
	}
	good := []string{
		`{"url":"https://example.com/{{ ctx.asset_id }}"}`,
		`{"url":"{{ ctx.target }}"}`,
	}
	for _, raw := range good {
		if _, err := parseHTTPRequestConfig(json.RawMessage(raw)); err != nil {
			t.Errorf("unexpected error for %s: %v", raw, err)
		}
	}
}

func TestGraphValidate_RejectsBadHTTPRequestConfig(t *testing.T) {
	g := Graph{Nodes: []GraphNode{
		{ID: "t", Type: "trigger.manual", Config: json.RawMessage(`{}`)},
		{ID: "h", Type: nodeTypeHTTPRequest, Config: json.RawMessage(`{"url":"not a url"}`)},
	}}
	if err := g.Validate(); err == nil || !strings.Contains(err.Error(), `node "h"`) {
		t.Fatalf("expected node config error, got %v", err)
	}
}

type httpFlowEnv struct {
	exec  *Executor
	runs  *memory.WorkflowRunRepo
	queue *recordingQueue
	seen  *[]map[string]any
}

func newHTTPFlow(t *testing.T, nodeCfg string) httpFlowEnv {
	t.Helper()
	seen := &[]map[string]any{}
	Register(recordNode{}.Schema(), func(Deps) Node { return recordNode{seen: seen} })

	graph := `{"nodes":[` +
		`{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":` + nodeCfg + `},` +
		`{"id":"ok","type":"action.record_test","config":{}},` +
		`{"id":"bad","type":"action.record_test","config":{}}],` +
		`"edges":[` +
		`{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"},` +
		`{"from_node":"http","from_port":"out","to_node":"ok","to_port":"in"},` +
		`{"from_node":"http","from_port":"error","to_node":"bad","to_port":"in"}]}`
	var g Graph
	if err := json.Unmarshal([]byte(graph), &g); err != nil {
		t.Fatal(err)
	}
	if err := g.Validate(); err != nil {
		t.Fatalf("graph invalid: %v", err)
	}

	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{
		ID: "wf_1", WorkspaceID: "ws_1", Name: "Hook", Enabled: true,
		TriggerType: "trigger.manual", Graph: graph, CreatedBy: "usr_1",
	})
	_, _ = runs.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", Status: "pending",
		TriggerData: `{"asset_id":"asset 1","filename":"cat \"1\".png"}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return httpFlowEnv{exec: exec, runs: runs, queue: q, seen: seen}
}

func (e httpFlowEnv) payload(t *testing.T) jobspec.WorkflowHTTPRequestPayload {
	t.Helper()
	if len(e.queue.jobs) != 1 || e.queue.jobs[0].Type != queue.JobTypeWorkflowHTTPRequest {
		t.Fatalf("expected one http_request job, got %+v", e.queue.jobs)
	}
	var p jobspec.WorkflowHTTPRequestPayload
	if err := json.Unmarshal([]byte(e.queue.jobs[0].Payload), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHTTPRequestNode_EnqueuesWithoutSecretsAndBuildsRequest(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com/a/{{ ctx.asset_id }}","method":"put",`+
		`"headers":{"Authorization":"Bearer tok"},"secret":"whsec_c2VjcmV0",`+
		`"body":"{\"name\":\"{{ ctx.filename }}\"}"}`)
	if len(*env.seen) != 0 {
		t.Fatal("downstream nodes must not run before the request settles")
	}
	raw := env.queue.jobs[0].Payload
	if strings.Contains(raw, "whsec_") || strings.Contains(raw, "Bearer tok") {
		t.Fatalf("job payload leaks credentials: %s", raw)
	}
	p := env.payload(t)
	if p.WorkspaceID != "ws_1" || p.Continuation.NodeID != "http" || !strings.HasPrefix(p.MessageID, "msg_") {
		t.Fatalf("unexpected payload %+v", p)
	}

	req, err := env.exec.BuildHTTPRequest(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != http.MethodPut || req.URL != "https://hooks.example.com/a/asset%201" {
		t.Fatalf("unexpected method/url %s %s", req.Method, req.URL)
	}
	if req.Headers["Authorization"] != "Bearer tok" || req.Headers["Content-Type"] != "application/json" {
		t.Fatalf("unexpected headers %v", req.Headers)
	}
	if string(req.Body) != `{"name":"cat \"1\".png"}` {
		t.Fatalf("unexpected body %s", req.Body)
	}
	if req.Secret != "whsec_c2VjcmV0" || req.MessageID != p.MessageID {
		t.Fatal("secret/message id not carried into request")
	}
}

func TestHTTPRequestNode_DefaultBodyEnvelope(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	req, err := env.exec.BuildHTTPRequest(context.Background(), env.payload(t))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			RunID   string         `json:"run_id"`
			Context map[string]any `json:"context"`
		} `json:"data"`
	}
	if err = json.Unmarshal(req.Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Type != "workflow.http_request" || body.Data.RunID != "run_1" ||
		body.Data.Context["asset_id"] != "asset 1" {
		t.Fatalf("unexpected envelope %s", req.Body)
	}
	for k := range body.Data.Context {
		if strings.HasPrefix(k, "__") {
			t.Fatalf("internal key %q leaked into payload", k)
		}
	}
}

func TestHTTPRequestNode_SettleSuccessContinuesOut(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	p := env.payload(t)
	resp := &webhook.Response{
		Status: 201, Body: `{"id":"remote_9"}`,
		Headers: map[string]string{"content-type": "application/json"},
	}
	if err := env.exec.SettleHTTPRequest(context.Background(), p.Continuation, resp, nil); err != nil {
		t.Fatal(err)
	}
	if len(*env.seen) != 1 {
		t.Fatalf("expected the out successor to run once, got %d", len(*env.seen))
	}
	got := (*env.seen)[0]
	if got["http_status"] != float64(201) && got["http_status"] != 201 {
		t.Fatalf("http_status not in context: %v", got)
	}
	if parsed, _ := got["http_response_json"].(map[string]any); parsed["id"] != "remote_9" {
		t.Fatalf("http_response_json not parsed: %v", got)
	}
	run, _ := env.runs.GetByID(context.Background(), "run_1")
	if run.Status != workflowRunStatusCompleted {
		t.Fatalf("run status = %q", run.Status)
	}
	steps, _ := env.runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.NodeID == "http" && s.Status != workflowRunStatusCompleted {
			t.Fatalf("http step status = %q", s.Status)
		}
	}
}

func TestHTTPRequestNode_SettleFailureContinuesError(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	p := env.payload(t)
	resp := &webhook.Response{Status: 404, Body: "nope"}
	sendErr := &webhook.StatusError{Response: *resp}
	if err := env.exec.SettleHTTPRequest(context.Background(), p.Continuation, resp, sendErr); err != nil {
		t.Fatalf("error port handled the failure, expected nil, got %v", err)
	}
	if len(*env.seen) != 1 || (*env.seen)[0]["http_error"] == nil {
		t.Fatalf("expected error successor with http_error, got %v", *env.seen)
	}
	steps, _ := env.runs.ListSteps(context.Background(), "run_1")
	found := false
	for _, s := range steps {
		if s.NodeID == "http" {
			found = true
			if s.Status != workflowRunStatusFailed {
				t.Fatalf("http step status = %q", s.Status)
			}
		}
	}
	if !found {
		t.Fatal("http step not recorded")
	}
}

func TestHTTPRequestNode_SettleFailureWithoutErrorPortFailsRun(t *testing.T) {
	seen := &[]map[string]any{}
	Register(recordNode{}.Schema(), func(Deps) Node { return recordNode{seen: seen} })
	graph := `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"https://hooks.example.com"}}],` +
		`"edges":[{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"}]}`
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{ID: "wf_1", WorkspaceID: "ws_1", Graph: graph, TriggerType: "trigger.manual"})
	_, _ = runs.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", TriggerData: `{}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatal(err)
	}
	var p jobspec.WorkflowHTTPRequestPayload
	_ = json.Unmarshal([]byte(q.jobs[0].Payload), &p)

	sendErr := errors.New("connection refused")
	if err := exec.SettleHTTPRequest(context.Background(), p.Continuation, nil, sendErr); err != nil {
		t.Fatalf("a failed run is recorded, not returned: %v", err)
	}
	run, _ := runs.GetByID(context.Background(), "run_1")
	if run.Status != workflowRunStatusFailed {
		t.Fatalf("run status = %q, want failed", run.Status)
	}
}

func TestBuildHTTPRequest_RemovedNodeIsDistinctFromDeletedWorkflow(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	p := env.payload(t)
	p.Continuation.NodeID = "gone"
	_, err := env.exec.BuildHTTPRequest(context.Background(), p)
	if !errors.Is(err, ErrHTTPNodeRemoved) || errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrHTTPNodeRemoved only, got %v", err)
	}

	p = env.payload(t)
	p.Continuation.WorkflowID = "wf_missing"
	if _, err = env.exec.BuildHTTPRequest(context.Background(), p); !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for a deleted workflow, got %v", err)
	}
}

func TestHTTPRequestNode_WholeURLPlaceholderIsNotEscaped(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"{{ ctx.target }}"}`)
	p := env.payload(t)
	p.Continuation.ContextJSON = `{"target":"https://receiver.example/hook?a=1"}`
	req, err := env.exec.BuildHTTPRequest(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL != "https://receiver.example/hook?a=1" {
		t.Fatalf("url = %q", req.URL)
	}

	// The substituted value is still validated.
	p.Continuation.ContextJSON = `{"target":"ftp://receiver.example/hook"}`
	if _, err = env.exec.BuildHTTPRequest(context.Background(), p); err == nil {
		t.Fatal("expected a scheme error for a non-http target")
	}
	p.Continuation.ContextJSON = `{}`
	if _, err = env.exec.BuildHTTPRequest(context.Background(), p); err == nil {
		t.Fatal("expected an error for an empty target")
	}
}

func TestRenderURL_ComponentsStillEscaped(t *testing.T) {
	data := map[string]any{"name": "a b/c"}
	if got := renderURL("https://x.example/{{ ctx.name }}", data); got != "https://x.example/a%20b%2Fc" {
		t.Fatalf("got %q", got)
	}
}

func TestHTTPRequestNode_BodyEscapingFollowsEffectiveContentType(t *testing.T) {
	body := `{\"name\":\"{{ ctx.filename }}\"}`
	ctxJSON := `{"filename":"cat \"1\".png"}`
	cases := []struct {
		name, cfg, wantBody, wantCT string
	}{
		{
			"header overrides default json to text",
			`{"url":"https://h.example","headers":{"Content-Type":"text/plain"},"body":"` + body + `"}`,
			`{"name":"cat "1".png"}`, "text/plain",
		},
		{
			"header json beats content_type text",
			`{"url":"https://h.example","content_type":"text/plain",` +
				`"headers":{"content-type":"application/json"},"body":"` + body + `"}`,
			`{"name":"cat \"1\".png"}`, "application/json",
		},
		{
			"content_type text without header",
			`{"url":"https://h.example","content_type":"text/plain","body":"` + body + `"}`,
			`{"name":"cat "1".png"}`, "text/plain",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			env := newHTTPFlow(t, c.cfg)
			p := env.payload(t)
			p.Continuation.ContextJSON = ctxJSON
			req, err := env.exec.BuildHTTPRequest(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			if string(req.Body) != c.wantBody {
				t.Errorf("body = %s, want %s", req.Body, c.wantBody)
			}
			got, _ := headerLookup(req.Headers, "content-type")
			if got != c.wantCT {
				t.Errorf("content-type = %q, want %q", got, c.wantCT)
			}
		})
	}
}

func TestHTTPRequestNode_SettleClearsPreviousHTTPOutputs(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	p := env.payload(t)
	// Context as left behind by an earlier HTTP node that returned JSON and
	// then a handled failure.
	p.Continuation.ContextJSON = `{"asset_id":"a1","http_status":200,"http_response":"{}",` +
		`"http_response_json":{"old":true},"http_error":"old failure","http_duration_ms":5}`

	resp := &webhook.Response{Status: 204, Headers: map[string]string{}}
	if err := env.exec.SettleHTTPRequest(context.Background(), p.Continuation, resp, nil); err != nil {
		t.Fatal(err)
	}
	if len(*env.seen) != 1 {
		t.Fatalf("expected the out successor to run, got %d", len(*env.seen))
	}
	got := (*env.seen)[0]
	for _, stale := range []string{"http_response_json", "http_error"} {
		if _, ok := got[stale]; ok {
			t.Errorf("stale %s survived into the new outcome: %v", stale, got)
		}
	}
	if got["asset_id"] != "a1" || got["http_status"] != float64(204) && got["http_status"] != 204 {
		t.Errorf("unexpected context %v", got)
	}
}

func TestHTTPRequestNode_ConvergingBranchesSettleTheirOwnStep(t *testing.T) {
	seen := &[]map[string]any{}
	Register(recordNode{}.Schema(), func(Deps) Node { return recordNode{seen: seen} })
	graph := `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"fan","type":"control.fan_out","config":{}},` +
		`{"id":"a","type":"action.record_test","config":{}},` +
		`{"id":"b","type":"action.record_test","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"https://hooks.example.com"}}],` +
		`"edges":[` +
		`{"from_node":"trigger","from_port":"out","to_node":"fan","to_port":"in"},` +
		`{"from_node":"fan","from_port":"out","to_node":"a","to_port":"in"},` +
		`{"from_node":"fan","from_port":"out","to_node":"b","to_port":"in"},` +
		`{"from_node":"a","from_port":"out","to_node":"http","to_port":"in"},` +
		`{"from_node":"b","from_port":"out","to_node":"http","to_port":"in"}]}`
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{ID: "wf_1", WorkspaceID: "ws_1", Graph: graph, TriggerType: "trigger.manual"})
	_, _ = runs.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", TriggerData: `{}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatal(err)
	}
	if len(q.jobs) != 2 {
		t.Fatalf("expected one delivery job per incoming branch, got %d", len(q.jobs))
	}
	var first, second jobspec.WorkflowHTTPRequestPayload
	_ = json.Unmarshal([]byte(q.jobs[0].Payload), &first)
	_ = json.Unmarshal([]byte(q.jobs[1].Payload), &second)
	if first.Continuation.StepID == "" || first.Continuation.StepID == second.Continuation.StepID {
		t.Fatalf("each invocation needs its own step id: %q vs %q",
			first.Continuation.StepID, second.Continuation.StepID)
	}

	exec.MarkHTTPRequestAttempt(context.Background(), first.Continuation)
	sendErr := errors.New("receiver down")
	// With nothing wired to Error the run fails; only the step state is
	// under test here.
	if err := exec.SettleHTTPRequest(context.Background(), first.Continuation, nil, sendErr); err != nil &&
		!errors.Is(err, sendErr) {
		t.Fatal(err)
	}
	ok := &webhook.Response{Status: 200}
	if err := exec.SettleHTTPRequest(context.Background(), second.Continuation, ok, nil); err != nil {
		t.Fatal(err)
	}

	steps, _ := runs.ListSteps(context.Background(), "run_1")
	byID := map[string]repository.WorkflowRunStep{}
	for _, s := range steps {
		byID[s.ID] = s
	}
	if got := byID[first.Continuation.StepID]; got.Status != workflowRunStatusFailed || got.Attempt != 2 {
		t.Errorf("first step = status %q attempt %d, want failed/2", got.Status, got.Attempt)
	}
	if got := byID[second.Continuation.StepID]; got.Status != workflowRunStatusCompleted || got.Attempt != 1 {
		t.Errorf("second step = status %q attempt %d, want completed/1", got.Status, got.Attempt)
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

func TestHTTPRequestNode_SettleReturnsStepPersistFailureWithoutContinuing(t *testing.T) {
	for name, sendErr := range map[string]error{"success": nil, "failure": errors.New("receiver down")} {
		t.Run(name, func(t *testing.T) {
			env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
			p := env.payload(t)
			persistErr := errors.New("database is locked")
			faulty := NewExecutor(Deps{
				Workflows: env.exec.deps.Workflows,
				Runs:      failingStepRuns{WorkflowRunRepository: env.runs, err: persistErr},
				Queue:     env.queue,
			})
			resp := &webhook.Response{Status: 200}
			if sendErr != nil {
				resp = nil
			}
			err := faulty.SettleHTTPRequest(context.Background(), p.Continuation, resp, sendErr)
			if !errors.Is(err, persistErr) {
				t.Fatalf("expected the persist failure, got %v", err)
			}
			if len(*env.seen) != 0 {
				t.Fatal("successors must not run when the outcome could not be recorded")
			}
			if run, _ := env.runs.GetByID(context.Background(), "run_1"); run.Status != workflowRunStatusCompleted {
				t.Fatalf("run must keep its provisional status, got %q", run.Status)
			}
		})
	}
}

func TestHTTPRequestNode_SettleWithoutStepIDIsAnError(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	cont := env.payload(t).Continuation
	cont.StepID = ""
	if err := env.exec.SettleHTTPRequest(context.Background(), cont, &webhook.Response{Status: 200}, nil); err == nil {
		t.Fatal("expected an error for a continuation without a step id")
	}
}

func TestHTTPRequestNode_SettleSuccessNeverOverwritesRecordedFailure(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	p := env.payload(t)

	// A sibling settlement recorded a failure between the provisional
	// completion and this settlement.
	failure := "sibling delivery failed"
	if err := env.runs.SetFinal(context.Background(), repository.SetWorkflowRunFinalParams{
		ID: "run_1", Status: workflowRunStatusFailed, Context: "{}", Error: &failure,
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.exec.SettleHTTPRequest(context.Background(), p.Continuation,
		&webhook.Response{Status: 200}, nil); err != nil {
		t.Fatal(err)
	}
	run, _ := env.runs.GetByID(context.Background(), "run_1")
	if run.Status != workflowRunStatusFailed || run.Error == nil || *run.Error != failure {
		t.Fatalf("recorded failure was overwritten: status=%q error=%v", run.Status, run.Error)
	}
}

func TestFinalizeRun_DoesNotOverwriteAnAlreadySettledRun(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	failure := "settled failure"
	// Settlement already recorded a failed result (the run was "running" or
	// provisionally completed before it).
	if err := env.runs.SetFinal(context.Background(), repository.SetWorkflowRunFinalParams{
		ID: "run_1", Status: workflowRunStatusFailed, Context: "{}", Error: &failure,
	}); err != nil {
		t.Fatal(err)
	}
	wf, _ := env.exec.deps.Workflows.GetByID(context.Background(), "ws_1", "wf_1")

	// The original Run() finishing late must not replace the settled result.
	if err := env.exec.finalizeRun(context.Background(), wf, "run_1", NewRunContext(nil), nil); err != nil {
		t.Fatal(err)
	}
	run, _ := env.runs.GetByID(context.Background(), "run_1")
	if run.Status != workflowRunStatusFailed || run.Error == nil || *run.Error != failure {
		t.Fatalf("late provisional completion overwrote the settled failure: %q %v", run.Status, run.Error)
	}

	// While the run is still running it is finalized as before.
	if err := env.runs.SetStatus(context.Background(), "run_1", workflowRunStatusRunning); err != nil {
		t.Fatal(err)
	}
	if err := env.exec.finalizeRun(context.Background(), wf, "run_1", NewRunContext(nil), nil); err != nil {
		t.Fatal(err)
	}
	if run, _ = env.runs.GetByID(context.Background(), "run_1"); run.Status != workflowRunStatusCompleted {
		t.Fatalf("a running run must be finalized, got %q", run.Status)
	}
}

func TestHTTPRequestNode_FastSettlementIsNotOverwrittenByProvisionalCompletion(t *testing.T) {
	graph := `{"nodes":[{"id":"trigger","type":"trigger.manual","config":{}},` +
		`{"id":"http","type":"action.http_request","config":{"url":"https://hooks.example.com"}}],` +
		`"edges":[{"from_node":"trigger","from_port":"out","to_node":"http","to_port":"in"}]}`
	workflows := memory.NewWorkflowRepo()
	runs := memory.NewWorkflowRunRepo()
	workflows.Seed(repository.Workflow{ID: "wf_1", WorkspaceID: "ws_1", Graph: graph, TriggerType: "trigger.manual"})
	_, _ = runs.Create(context.Background(), repository.CreateWorkflowRunParams{
		ID: "run_1", WorkflowID: "wf_1", WorkspaceID: "ws_1", TriggerData: `{}`, Context: `{}`,
	})
	q := &recordingQueue{}
	exec := NewExecutor(Deps{Workflows: workflows, Runs: runs, Queue: q})
	// A worker claims the job the moment it is enqueued, and the delivery
	// fails permanently - all before executeNode has returned.
	q.onEnqueue = func(j dbgen.Job) {
		var p jobspec.WorkflowHTTPRequestPayload
		if err := json.Unmarshal([]byte(j.Payload), &p); err != nil {
			t.Error(err)
			return
		}
		down := errors.New("receiver down")
		if err := exec.SettleHTTPRequest(context.Background(), p.Continuation, nil, down); err != nil {
			t.Error(err)
		}
	}
	if err := exec.Run(context.Background(), "run_1"); err != nil {
		t.Fatalf("Run: %v", err)
	}

	run, _ := runs.GetByID(context.Background(), "run_1")
	if run.Status != workflowRunStatusFailed || run.Error == nil {
		t.Fatalf("run = %q (error %v), want the settled failure", run.Status, run.Error)
	}
	steps, _ := runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.NodeID == "http" && s.Status != workflowRunStatusFailed {
			t.Fatalf("http step = %q, want failed (settlement was overwritten)", s.Status)
		}
	}
}

func TestHTTPRequestNode_StepStaysRunningUntilSettled(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	steps, _ := env.runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.NodeID == "http" && s.Status != workflowRunStatusRunning {
			t.Fatalf("queued http step = %q, want running until its delivery settles", s.Status)
		}
	}
}

func TestHTTPRequestNode_ReplayedSettlementDoesNotScheduleSuccessorsAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		resp    *webhook.Response
		sendErr error
	}{
		"success": {resp: &webhook.Response{Status: 200}},
		"failure": {sendErr: errors.New("receiver down")},
	} {
		t.Run(name, func(t *testing.T) {
			env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
			cont := env.payload(t).Continuation

			// The worker settles, then dies before CompleteJob; stall recovery
			// replays the job, which delivers again and settles again.
			for range 3 {
				if err := env.exec.SettleHTTPRequest(context.Background(), cont, tc.resp, tc.sendErr); err != nil {
					t.Fatal(err)
				}
			}
			if len(*env.seen) != 1 {
				t.Fatalf("successors ran %d times, want exactly once", len(*env.seen))
			}
		})
	}
}

func TestHTTPRequestNode_ReplayKeepsTheFirstRecordedOutcome(t *testing.T) {
	env := newHTTPFlow(t, `{"url":"https://hooks.example.com"}`)
	cont := env.payload(t).Continuation
	if err := env.exec.SettleHTTPRequest(context.Background(), cont, &webhook.Response{Status: 200}, nil); err != nil {
		t.Fatal(err)
	}
	// A replay that happens to fail must not rewrite the step.
	if err := env.exec.SettleHTTPRequest(context.Background(), cont, nil, errors.New("late failure")); err != nil {
		t.Fatal(err)
	}
	steps, _ := env.runs.ListSteps(context.Background(), "run_1")
	for _, s := range steps {
		if s.ID == cont.StepID && (s.Status != workflowRunStatusCompleted || s.Error != nil) {
			t.Fatalf("step = %q error %v, want the first (completed) outcome", s.Status, s.Error)
		}
	}
}
