package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"damask/server/internal/apperr"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/jobspec"
	"damask/server/internal/queue"
	"damask/server/internal/webhook"
	"damask/server/internal/workflow"
)

// jobWorkflowHTTPRequest delivers the request of a workflow action.http_request
// node. Transient failures (network errors, timeouts, 408/429/5xx) are returned
// as plain errors so the queue retries them with its backoff; only once the
// attempt budget is spent — or on a permanent failure (4xx, blocked address,
// invalid config) — is the workflow continued down the node's error port.
func (s *JobServer) jobWorkflowHTTPRequest(ctx context.Context, job dbgen.Job) error {
	var p jobspec.WorkflowHTTPRequestPayload
	if err := json.Unmarshal([]byte(job.Payload), &p); err != nil {
		return queue.Permanent(fmt.Errorf("jobWorkflowHTTPRequest: unmarshal: %w", err))
	}
	if p.WorkspaceID == "" || p.Continuation.WorkspaceID != p.WorkspaceID {
		return queue.Permanent(errors.New("jobWorkflowHTTPRequest: workspace mismatch"))
	}
	if s.workflowExec == nil {
		return errors.New("jobWorkflowHTTPRequest: workflow executor not configured")
	}

	req, err := s.workflowExec.BuildHTTPRequest(ctx, p)
	switch {
	case errors.Is(err, apperr.ErrNotFound):
		// Workflow deleted since the job was queued: its runs went with it.
		return queue.Permanent(err)
	case errors.Is(err, workflow.ErrHTTPNodeRemoved),
		errors.Is(err, apperr.ErrInvalidInput),
		err != nil && job.Attempts >= queue.MaxAttemptsFor(job.Type):
		return s.settleHTTPRequest(ctx, job, p, nil, err)
	case err != nil:
		return err // e.g. transient DB error: let the queue retry
	}

	resp, sendErr := s.webhookClient.Send(ctx, req)
	if sendErr != nil && webhook.IsRetryable(sendErr) && job.Attempts < queue.MaxAttemptsFor(job.Type) {
		if markErr := s.workflowExec.MarkHTTPRequestAttempt(ctx, p.Continuation); markErr != nil {
			slog.WarnContext(ctx, "workflow http_request attempt counter not updated",
				"run_id", p.Continuation.RunID, "node_id", p.Continuation.NodeID, "error", markErr)
		}
		slog.WarnContext(ctx, "workflow http_request attempt failed; will retry",
			"run_id", p.Continuation.RunID, "node_id", p.Continuation.NodeID,
			"attempt", job.Attempts, "error", sendErr)
		return sendErr
	}
	var respPtr *webhook.Response
	if resp.Status != 0 {
		respPtr = &resp
	}
	return s.settleHTTPRequest(ctx, job, p, respPtr, sendErr)
}

// settleHTTPRequest continues the workflow from the node's out or error port.
//
// If settlement itself fails the job must not complete: the workflow has not
// seen the outcome. The error is returned so the queue retries, which sends
// the request again with the same webhook-id (receivers de-duplicate on it);
// only once the attempt budget is spent is it failed for good. A delivery
// failure that settled fine is still reported to the queue (as permanent, so
// it is not retried again) to keep it visible in the jobs list.
func (s *JobServer) settleHTTPRequest(
	ctx context.Context,
	job dbgen.Job,
	p jobspec.WorkflowHTTPRequestPayload,
	resp *webhook.Response,
	sendErr error,
) error {
	if settleErr := s.workflowExec.SettleHTTPRequest(ctx, p.Continuation, resp, sendErr); settleErr != nil {
		slog.ErrorContext(ctx, "workflow http_request settlement failed",
			"run_id", p.Continuation.RunID, "node_id", p.Continuation.NodeID,
			"attempt", job.Attempts, "error", settleErr)
		if job.Attempts < queue.MaxAttemptsFor(job.Type) {
			return settleErr
		}
		return queue.Permanent(settleErr)
	}
	if sendErr != nil {
		return queue.Permanent(sendErr)
	}
	return nil
}
