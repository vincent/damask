package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"damask/server/internal/apperr"
	"damask/server/internal/jobspec"
	"damask/server/internal/queue"
	"damask/server/internal/webhook"
)

const (
	nodeTypeHTTPRequest = "action.http_request"

	httpContentTypeJSON = "application/json"

	// Run-context keys written once the request settles.
	outputKeyHTTPStatus       = "http_status"
	outputKeyHTTPResponse     = "http_response"
	outputKeyHTTPResponseJSON = "http_response_json"
	outputKeyHTTPError        = "http_error"
	outputKeyHTTPDurationMS   = "http_duration_ms"

	// maxContextResponseBody bounds the response body copied into the run
	// context (which is persisted on every step).
	maxContextResponseBody = 16 << 10
	maxHTTPTimeoutSeconds  = 120
)

// httpOutputKeys are all the run-context keys an http_request node writes.
var httpOutputKeys = []string{
	outputKeyHTTPStatus,
	outputKeyHTTPResponse,
	outputKeyHTTPResponseJSON,
	outputKeyHTTPError,
	outputKeyHTTPDurationMS,
}

// reservedHTTPHeaders cannot be set through node config: signature headers
// are computed per attempt, the rest are owned by net/http.
// Keys are lowercase.
var reservedHTTPHeaders = map[string]struct{}{
	strings.ToLower(webhook.HeaderID):        {},
	strings.ToLower(webhook.HeaderTimestamp): {},
	strings.ToLower(webhook.HeaderSignature): {},
	"host":                                   {},
	"content-length":                         {},
	"transfer-encoding":                      {},
	"connection":                             {},
}

var allowedHTTPMethods = map[string]struct{}{
	http.MethodGet: {}, http.MethodPost: {}, http.MethodPut: {}, http.MethodPatch: {}, http.MethodDelete: {},
}

func httpRequestSchemaFn() NodeSchema {
	return NodeSchema{
		Type:     nodeTypeHTTPRequest,
		Label:    "HTTP Request",
		Category: nodeCategoryAction,
		Description: "Sends an HTTP request (webhook) through the job queue, with retries and optional " +
			"Standard Webhooks HMAC signing. Use {{ ctx.key }} in the URL, headers and body.",
		Inputs: []Port{{ID: "in", Label: "In"}},
		Outputs: []Port{
			{ID: portOut, Label: labelOut},
			{ID: portContinued, Label: labelContinued},
			{ID: portError, Label: labelError},
		},
		ConfigSchema: mustConfigSchema(`{"type":"object","properties":{` +
			`"url":{"type":"string","title":"URL","placeholder":"https://example.com/hooks/damask"},` +
			`"method":{"type":"string","title":"Method","enum":["POST","PUT","PATCH","DELETE","GET"],"default":"POST"},` +
			`"headers":{"type":"object","title":"Headers","format":"json"},` +
			`"body":{"type":"string","title":"Body Template","format":"template","description":"Leave empty to send the run context as a JSON event."},` +
			`"content_type":{"type":"string","title":"Content Type","placeholder":"application/json"},` +
			`"secret":{"type":"string","title":"Signing Secret","description":"When set, requests carry Standard Webhooks signature headers (webhook-id, webhook-timestamp, webhook-signature)."},` +
			`"timeout_seconds":{"type":"number","title":"Timeout (seconds)","default":30}` +
			`},"required":["url"],"additionalProperties":false}`),
	}
}

type httpRequestConfig struct {
	URL            string            `json:"url"`
	Method         string            `json:"method"`
	Headers        map[string]string `json:"headers"`
	Body           string            `json:"body"`
	ContentType    string            `json:"content_type"`
	Secret         string            `json:"secret"`
	TimeoutSeconds float64           `json:"timeout_seconds"`
}

func parseHTTPRequestConfig(raw json.RawMessage) (httpRequestConfig, error) {
	var c httpRequestConfig
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &c); err != nil {
			return c, fmt.Errorf("invalid http_request config: %w", apperr.ErrInvalidInput)
		}
	}
	c.URL = strings.TrimSpace(c.URL)
	c.Method = strings.ToUpper(strings.TrimSpace(c.Method))
	if c.Method == "" {
		c.Method = http.MethodPost
	}
	c.ContentType = strings.TrimSpace(c.ContentType)
	if c.ContentType == "" {
		c.ContentType = httpContentTypeJSON
	}
	if c.URL == "" {
		return c, fmt.Errorf("http_request: url is required: %w", apperr.ErrInvalidInput)
	}
	if _, ok := allowedHTTPMethods[c.Method]; !ok {
		return c, fmt.Errorf("http_request: unsupported method %q: %w", c.Method, apperr.ErrInvalidInput)
	}
	if c.TimeoutSeconds < 0 || c.TimeoutSeconds > maxHTTPTimeoutSeconds {
		return c, fmt.Errorf("http_request: timeout_seconds must be between 1 and %d: %w",
			maxHTTPTimeoutSeconds, apperr.ErrInvalidInput)
	}
	for k := range c.Headers {
		if _, reserved := reservedHTTPHeaders[strings.ToLower(strings.TrimSpace(k))]; reserved {
			return c, fmt.Errorf("http_request: header %q cannot be set: %w", k, apperr.ErrInvalidInput)
		}
	}
	// Validate the URL shape with placeholders blanked out, so templated
	// paths still get scheme and credential checks at save time. A URL that
	// starts with a placeholder is only checked once rendered.
	if strings.HasPrefix(c.URL, "{{") {
		return c, nil
	}
	if _, err := webhook.ValidateURL(templatePattern.ReplaceAllString(c.URL, "x")); err != nil {
		return c, fmt.Errorf("http_request: %w: %w", err, apperr.ErrInvalidInput)
	}
	return c, nil
}

func validateHTTPRequestConfig(raw json.RawMessage) error {
	_, err := parseHTTPRequestConfig(raw)
	return err
}

type httpRequestNode struct {
	deps   Deps
	schema NodeSchema
}

func (n httpRequestNode) Schema() NodeSchema { return n.schema }

// DefersStepCompletion: SettleHTTPRequest records the step's real outcome.
func (n httpRequestNode) DefersStepCompletion() bool { return true }

// InjectContinuation always seeds a continuation — unlike the other async
// nodes — because the queued delivery outcome decides between the out and
// error ports and must be recorded on the run even with nothing wired.
// NodeID is this node, not a successor; see Executor.SettleHTTPRequest.
func (n httpRequestNode) InjectContinuation(
	rc *RunContext,
	_ *Graph,
	nodeID, runID, workflowID, workspaceID string,
) {
	rc.Set(rcKeyContinuation, NodeContinuation{
		RunID:       runID,
		NodeID:      nodeID,
		WorkflowID:  workflowID,
		WorkspaceID: workspaceID,
	})
}

func (n httpRequestNode) Execute(
	ctx context.Context,
	rc *RunContext,
	cfg json.RawMessage,
) (string, map[string]any, error) {
	if _, err := parseHTTPRequestConfig(cfg); err != nil {
		return "", nil, err
	}
	if n.deps.Queue == nil {
		return "", nil, errors.New("workflow http_request dependencies not configured")
	}
	cont := snapshotContinuation(rc)
	if cont == nil {
		return "", nil, errors.New("http_request: missing workflow continuation")
	}
	if cont.StepID = stepIDFrom(ctx); cont.StepID == "" {
		return "", nil, errors.New("http_request: missing step id")
	}
	payload, err := json.Marshal(jobspec.WorkflowHTTPRequestPayload{
		WorkspaceID:  cont.WorkspaceID,
		MessageID:    "msg_" + newID(),
		Continuation: *cont,
	})
	if err != nil {
		return "", nil, err
	}
	_, err = n.deps.Queue.Enqueue(ctx, cont.WorkspaceID, queue.JobTypeWorkflowHTTPRequest, string(payload))
	if err != nil {
		return "", nil, err
	}
	return portContinued, nil, nil
}

// ErrHTTPNodeRemoved reports that the workflow still exists but no longer has
// the http_request node a queued job was created for (it was edited out
// while the delivery was pending). Unlike a deleted workflow, the run
// survives, so the caller must still settle it.
var ErrHTTPNodeRemoved = errors.New("http_request node was removed from the workflow")

// BuildHTTPRequest renders the outbound request for a queued http_request
// node from the current workflow graph and the context snapshot taken when
// the node ran.
func (e *Executor) BuildHTTPRequest(
	ctx context.Context,
	p jobspec.WorkflowHTTPRequestPayload,
) (webhook.Request, error) {
	cont := p.Continuation
	wf, err := e.deps.Workflows.GetByID(ctx, p.WorkspaceID, cont.WorkflowID)
	if err != nil {
		return webhook.Request{}, err
	}
	var graph Graph
	if err = json.Unmarshal([]byte(wf.Graph), &graph); err != nil {
		return webhook.Request{}, fmt.Errorf("invalid graph JSON: %w", apperr.ErrInvalidInput)
	}
	node, ok := nodesByID(graph.Nodes)[cont.NodeID]
	if !ok || node.Type != nodeTypeHTTPRequest {
		return webhook.Request{}, fmt.Errorf("http_request node %q: %w", cont.NodeID, ErrHTTPNodeRemoved)
	}
	cfg, err := parseHTTPRequestConfig(node.Config)
	if err != nil {
		return webhook.Request{}, err
	}

	data := publicContext(jsonToMap(cont.ContextJSON))
	req := webhook.Request{
		Method:    cfg.Method,
		URL:       renderURL(cfg.URL, data),
		Headers:   make(map[string]string, len(cfg.Headers)+1),
		MessageID: p.MessageID,
		Secret:    cfg.Secret,
		Timeout:   time.Duration(cfg.TimeoutSeconds * float64(time.Second)),
	}
	if _, err = webhook.ValidateURL(req.URL); err != nil {
		return webhook.Request{}, fmt.Errorf("http_request: rendered %w: %w", err, apperr.ErrInvalidInput)
	}
	for k, v := range cfg.Headers {
		req.Headers[strings.TrimSpace(k)] = renderTemplate(v, data, templateModeHeader)
	}

	if cfg.Method != http.MethodGet {
		// Resolve the Content-Type once: it picks the template escaping and
		// is the value actually sent, so a configured header wins for both.
		contentType, set := headerLookup(req.Headers, "content-type")
		if !set {
			contentType = cfg.ContentType
			req.Headers["Content-Type"] = contentType
		}
		req.Body, err = renderHTTPBody(cfg, contentType, data, cont, p.MessageID)
		if err != nil {
			return webhook.Request{}, err
		}
	}
	return req, nil
}

// renderURL renders the URL template. Placeholders inside a literal URL are
// percent-encoded as components; a URL that is a single placeholder is the
// whole address, so it is substituted as-is (and then validated like any
// other URL) instead of having its "://" escaped.
func renderURL(tmpl string, data map[string]any) string {
	tmpl = strings.TrimSpace(tmpl)
	if templatePattern.FindString(tmpl) == tmpl {
		return strings.TrimSpace(renderTemplate(tmpl, data, templateModeText))
	}
	return renderTemplate(tmpl, data, templateModeURL)
}

func renderHTTPBody(
	cfg httpRequestConfig,
	contentType string,
	data map[string]any,
	cont NodeContinuation,
	msgID string,
) ([]byte, error) {
	if strings.TrimSpace(cfg.Body) != "" {
		mode := templateModeText
		if isJSONContentType(contentType) {
			mode = templateModeJSON
		}
		return []byte(renderTemplate(cfg.Body, data, mode)), nil
	}
	// Default body: a Standard Webhooks-style event envelope.
	return json.Marshal(httpEventEnvelope{
		ID:        msgID,
		Type:      "workflow.http_request",
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Data: httpEventData{
			WorkflowID:  cont.WorkflowID,
			RunID:       cont.RunID,
			NodeID:      cont.NodeID,
			WorkspaceID: cont.WorkspaceID,
			Context:     data,
		},
	})
}

type httpEventEnvelope struct {
	ID        string        `json:"id"`
	Type      string        `json:"type"`
	Timestamp string        `json:"timestamp"`
	Data      httpEventData `json:"data"`
}

type httpEventData struct {
	WorkflowID  string         `json:"workflow_id"`
	RunID       string         `json:"run_id"`
	NodeID      string         `json:"node_id"`
	WorkspaceID string         `json:"workspace_id"`
	Context     map[string]any `json:"context"`
}

// SettleHTTPRequest records the final outcome of a queued http_request node
// and continues the run from its out port (success) or error port (sendErr
// non-nil, after the queue's retries are exhausted or for a permanent error).
// It returns an error only when settlement did not take effect (workflow or
// step could not be loaded or saved); a run that fails as a result is
// recorded on the run and is not an error here.
func (e *Executor) SettleHTTPRequest(
	ctx context.Context,
	cont NodeContinuation,
	resp *webhook.Response,
	sendErr error,
) error {
	wf, err := e.deps.Workflows.GetByID(ctx, cont.WorkspaceID, cont.WorkflowID)
	if err != nil {
		return err
	}
	var graph Graph
	if err = json.Unmarshal([]byte(wf.Graph), &graph); err != nil {
		return err
	}

	rc := NewRunContext(jsonToMap(cont.ContextJSON))
	rc.Delete(rcKeyContinuation)
	// httpOutcomeUpdates only sets the keys that apply to this outcome and
	// Merge never removes any, so outputs of an earlier HTTP node would
	// otherwise survive and mix with this one (e.g. a stale http_error or
	// http_response_json).
	for _, key := range httpOutputKeys {
		rc.Delete(key)
	}
	rc.Merge(httpOutcomeUpdates(resp, sendErr))

	// Claim the step first. The conditional update lets exactly one
	// settlement of this invocation continue the run: if the worker died
	// after settling but before the job completed, stall recovery replays
	// the job and must not schedule the successors a second time. If the
	// claim itself fails nothing has been continued yet, so the caller can
	// retry. (Downstream work is therefore at-most-once: a crash after the
	// claim and before the run result is saved is not resumed.)
	claimed, err := e.settleHTTPStep(ctx, cont, rc, sendErr)
	if err != nil {
		return fmt.Errorf("record http_request step outcome: %w", err)
	}
	if !claimed {
		return nil
	}

	port := portOut
	if sendErr != nil {
		port = portError
		e.publishStepEvent(ctx, cont.WorkspaceID, rc, cont.RunID, cont.WorkflowID, cont.NodeID,
			workflowRunStatusFailed, sendErr.Error())
	} else {
		e.publishStepEvent(ctx, cont.WorkspaceID, rc, cont.RunID, cont.WorkflowID, cont.NodeID,
			workflowRunStatusCompleted, "")
	}

	successors := graph.Successors(cont.NodeID, port)
	ctx = WithTriggerDepth(ctx, TriggerDepthFrom(ctx)+1)
	st := &runState{}
	runErr := e.walkSuccessors(ctx, st, &graph, successors, rc, cont.RunID, cont.WorkspaceID, cont.WorkflowID)
	if sendErr != nil && len(successors) == 0 {
		runErr = sendErr
	}
	if runErr == nil && st.paused.Load() {
		// A downstream async node took over; its job resumes or fails the run.
		return nil
	}

	// The run stays "running" while the node is paused, but a sibling
	// branch may have finalized it meanwhile. A failure always wins; a
	// success must never turn a failure recorded by a sibling back into
	// "completed" - so it is written only over a run that is not failed,
	// checked atomically with the write.
	var onlyIf []string
	if runErr == nil {
		onlyIf = []string{workflowRunStatusPending, workflowRunStatusRunning, workflowRunStatusCompleted}
	}
	// A failing run (including this node's own failed delivery) is recorded
	// on the run itself; only a failure to save that result is returned, so
	// the caller retries settlement exactly when it did not take effect.
	if _, persistErr := e.finalizeRunDetailed(ctx, wf, cont.RunID, rc, runErr, onlyIf...); persistErr != nil {
		return fmt.Errorf("record run result: %w", persistErr)
	}
	return nil
}

// settleHTTPStep moves the invoking step from running to its real outcome and
// reports whether this call did it (false: already settled).
func (e *Executor) settleHTTPStep(
	ctx context.Context,
	cont NodeContinuation,
	rc *RunContext,
	sendErr error,
) (bool, error) {
	if cont.StepID == "" {
		return false, errors.New("continuation has no step id")
	}
	if sendErr != nil {
		msg := sendErr.Error()
		return e.deps.Runs.SettleStep(ctx, cont.StepID, workflowRunStatusFailed, nil, &msg)
	}
	output := mustJSON(rc)
	return e.deps.Runs.SettleStep(ctx, cont.StepID, workflowRunStatusCompleted, &output, nil)
}

// MarkHTTPRequestAttempt bumps the step's attempt counter when the queue
// schedules a retry, so the run view shows delivery attempts.
func (e *Executor) MarkHTTPRequestAttempt(ctx context.Context, cont NodeContinuation) error {
	if cont.StepID == "" {
		return errors.New("continuation has no step id")
	}
	return e.deps.Runs.IncrementStepAttempt(ctx, cont.StepID)
}

func httpOutcomeUpdates(resp *webhook.Response, sendErr error) map[string]any {
	updates := map[string]any{}
	if sendErr != nil {
		updates[outputKeyHTTPError] = sendErr.Error()
	}
	if resp == nil || resp.Status == 0 {
		return updates
	}
	body := resp.Body
	if len(body) > maxContextResponseBody {
		body = body[:maxContextResponseBody]
	}
	updates[outputKeyHTTPStatus] = resp.Status
	updates[outputKeyHTTPResponse] = body
	updates[outputKeyHTTPDurationMS] = resp.DurationMS
	if isJSONContentType(resp.Headers["content-type"]) && !resp.Truncated && len(resp.Body) <= maxContextResponseBody {
		var parsed any
		if json.Unmarshal([]byte(resp.Body), &parsed) == nil {
			updates[outputKeyHTTPResponseJSON] = parsed
		}
	}
	return updates
}

func isJSONContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(strings.SplitN(ct, ";", 2)[0]))
	return ct == httpContentTypeJSON || strings.HasSuffix(ct, "+json")
}

func headerLookup(h map[string]string, name string) (string, bool) {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}

// publicContext drops internal bookkeeping keys ("__…") before the context
// is exposed to templates or sent to a third party.
func publicContext(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		if !strings.HasPrefix(k, "__") {
			out[k] = v
		}
	}
	return out
}

// ---- {{ ctx.path }} templates ----

type templateMode int

const (
	templateModeText   templateMode = iota // raw values
	templateModeJSON                       // values escaped for use inside a JSON document
	templateModeURL                        // values percent-encoded
	templateModeHeader                     // raw values, CR/LF stripped
)

var templatePattern = regexp.MustCompile(`\{\{\s*ctx((?:\.[A-Za-z0-9_-]+)*)\s*\}\}`)

// renderTemplate replaces {{ ctx }} / {{ ctx.a.b }} placeholders with values
// from data. Missing keys render as an empty string. In JSON mode a string
// is escaped without surrounding quotes (write "{{ ctx.filename }}"), while
// numbers, booleans, objects and {{ ctx }} itself render as JSON literals.
func renderTemplate(tmpl string, data map[string]any, mode templateMode) string {
	return templatePattern.ReplaceAllStringFunc(tmpl, func(match string) string {
		sub := templatePattern.FindStringSubmatch(match)
		val, ok := lookupPath(data, sub[1])
		if !ok || val == nil {
			return ""
		}
		return formatTemplateValue(val, mode)
	})
}

func lookupPath(data map[string]any, path string) (any, bool) {
	if path == "" {
		return data, true
	}
	var cur any = data
	for seg := range strings.SplitSeq(strings.TrimPrefix(path, "."), ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[seg]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func formatTemplateValue(val any, mode templateMode) string {
	s, isString := val.(string)
	if !isString {
		raw, err := json.Marshal(val)
		if err != nil {
			return ""
		}
		s = string(raw)
	}
	switch mode {
	case templateModeJSON:
		if !isString {
			return s
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		_ = enc.Encode(s)
		quoted := bytes.TrimSpace(buf.Bytes())
		return string(quoted[1 : len(quoted)-1])
	case templateModeURL:
		return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
	case templateModeHeader:
		return strings.NewReplacer("\r", "", "\n", "").Replace(s)
	case templateModeText:
		return s
	default:
		return s
	}
}

func init() {
	Register(httpRequestSchemaFn(), func(deps Deps) Node {
		return httpRequestNode{deps: deps, schema: httpRequestSchemaFn()}
	})
	RegisterConfigValidator(nodeTypeHTTPRequest, validateHTTPRequestConfig)
}
