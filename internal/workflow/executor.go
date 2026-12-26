package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"damask/server/internal/audit"
	"damask/server/internal/events"
	"damask/server/internal/repository"
	"damask/server/internal/telemetry"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	workflowRunStatusPending    = "pending"
	workflowRunStatusRunning    = "running"
	workflowRunStatusCompleted  = "completed"
	workflowRunStatusFailed     = "failed"
	workflowRunFailedEvent      = "workflow_run_failed"
	workflowRunStepUpdatedEvent = "workflow_run_step_updated"
	workflowRunStepErrorPort    = "error"
)

// runState is shared by every branch of a single executor invocation (Run,
// ResumeAt, SettleHTTPRequest). paused is set when any node hands off to an
// async job (portContinued). Async nodes also leave their step "running"
// until the job settles it, which is what other invocations see (see
// finishInvocation).
type runState struct {
	paused atomic.Bool
}

type Executor struct {
	deps Deps
}

func NewExecutor(deps Deps) *Executor {
	return &Executor{deps: deps}
}

func (e *Executor) Run(ctx context.Context, runID string) error {
	var err error
	ctx, span := tracer.Start(ctx, "workflow.run", trace.WithAttributes(attribute.String("workflow.run_id", runID)))
	defer telemetry.EndSpan(span, err)

	run, err := e.deps.Runs.GetByID(ctx, runID)
	if err != nil {
		telemetry.EndSpan(span, err)
		return err
	}

	wf, err := e.deps.Workflows.GetByID(ctx, run.WorkspaceID, run.WorkflowID)
	if err != nil {
		telemetry.EndSpan(span, err)
		return err
	}

	span.SetAttributes(
		attribute.String("workflow.id", wf.ID),
		attribute.String("damask.workspace_id", wf.WorkspaceID),
	)

	var graph Graph
	err = json.Unmarshal([]byte(wf.Graph), &graph)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "invalid graph JSON")
		_ = e.deps.Runs.SetFinal(ctx, repository.SetWorkflowRunFinalParams{
			ID:          runID,
			Status:      workflowRunStatusFailed,
			Context:     run.Context,
			Error:       ptr(err.Error()),
			CompletedAt: nowPtr(),
		})
		return err
	}

	rc := NewRunContext(jsonToMap(run.TriggerData))
	rc.Set("workspace_id", wf.WorkspaceID)
	rc.Set("workflow_id", wf.ID)
	rc.Set("workflow_created_by", wf.CreatedBy)

	err = e.deps.Runs.SetStatus(ctx, runID, workflowRunStatusRunning)
	if err != nil {
		return err
	}

	trigger, err := graph.TriggerNode()
	if err != nil {
		return err
	}
	// Mutations performed by workflow nodes carry a trigger depth so the
	// dispatcher refuses to fire triggers from them (recursion guard).
	ctx = WithTriggerDepth(ctx, TriggerDepthFrom(ctx)+1)
	st := &runState{}
	runErr := e.executeNode(ctx, st, &graph, trigger, rc, runID, wf.WorkspaceID, wf.ID)

	if runErr != nil {
		span.RecordError(runErr)
		span.SetStatus(codes.Error, runErr.Error())
	}
	if persistErr := e.finishInvocation(ctx, st, wf, runID, rc, runErr); persistErr != nil && runErr == nil {
		runErr = persistErr
	}
	return runErr
}

func (e *Executor) executeNode(
	ctx context.Context,
	st *runState,
	g *Graph,
	node GraphNode,
	rc *RunContext,
	runID, workspaceID, workflowID string,
) (err error) {
	ctx, span := tracer.Start(ctx, "workflow.step", trace.WithAttributes(
		attribute.String("workflow.node_id", node.ID),
		attribute.String("workflow.node_type", node.Type),
		attribute.String("workflow.run_id", runID),
	))
	defer func() { telemetry.EndSpan(span, err) }()

	n, err := Build(e.deps, node.Type)
	if err != nil {
		return err
	}

	if ci, ok := n.(ContinuationInjector); ok {
		ci.InjectContinuation(rc, g, node.ID, runID, workflowID, workspaceID)
	}

	stepID := newID()
	step, err := e.deps.Runs.CreateStep(ctx, repository.CreateWorkflowRunStepParams{
		ID:        stepID,
		RunID:     runID,
		NodeID:    node.ID,
		NodeType:  node.Type,
		Status:    workflowRunStatusRunning,
		Attempt:   1,
		InputCtx:  mustJSON(rc),
		StartedAt: nowPtr(),
	})
	if err != nil {
		return err
	}

	ctx = withStepID(ctx, step.ID)
	policy := retryPolicyFromConfig(node.Config)
	var outPort string
	var updates map[string]any
	var execErr error
	for attempt := 1; ; attempt++ {
		if attempt > 1 {
			_ = e.deps.Runs.IncrementStepAttempt(ctx, step.ID)
			span.AddEvent("retry", trace.WithAttributes(attribute.Int("attempt", attempt)))
		}
		outPort, updates, execErr = n.Execute(ctx, rc, node.Config)
		if execErr == nil || !policy.ShouldRetry(attempt, execErr) {
			break
		}
		time.Sleep(policy.WaitFor(attempt))
	}

	if execErr != nil {
		err = execErr
		span.RecordError(execErr)
		span.SetStatus(codes.Error, execErr.Error())
		_ = e.deps.Runs.SetStepFailed(ctx, stepID, execErr.Error())
		e.publishStepEvent(ctx, workspaceID, rc, runID, workflowID, node.ID, workflowRunStatusFailed, execErr.Error())
		errSuccessors := g.Successors(node.ID, workflowRunStepErrorPort)
		if walkErr := e.walkSuccessors(
			ctx,
			st,
			g,
			errSuccessors,
			rc.Clone(),
			runID,
			workspaceID,
			workflowID,
		); walkErr != nil {
			err = walkErr
			return err
		}
		if len(errSuccessors) > 0 {
			err = nil
			return nil
		}
		return err
	}

	rc.Merge(updates)
	rc.Delete(rcKeyContinuation)
	if outPort == portContinued {
		st.paused.Store(true)
	}

	span.SetAttributes(attribute.String("workflow.output_port", outPort))
	if d, ok := n.(StepDeferrer); ok && outPort == portContinued && d.DefersStepCompletion() {
		// The queued job may already have settled this step by now; writing
		// "completed" here could overwrite its outcome. It records the result.
		span.SetAttributes(attribute.Bool("workflow.step_deferred", true))
	} else {
		_ = e.deps.Runs.SetStepCompleted(ctx, stepID, mustJSON(rc))
		e.publishStepEvent(ctx, workspaceID, rc, runID, workflowID, node.ID, workflowRunStatusCompleted, "")
	}

	err = e.walkSuccessors(ctx, st, g, g.Successors(node.ID, outPort), rc, runID, workspaceID, workflowID)
	return err
}

func (e *Executor) walkSuccessors(
	ctx context.Context,
	st *runState,
	g *Graph,
	successors []GraphNode,
	rc *RunContext,
	runID, workspaceID, workflowID string,
) error {
	switch len(successors) {
	case 0:
		return nil
	case 1:
		return e.executeNode(ctx, st, g, successors[0], rc, runID, workspaceID, workflowID)
	default:
		// Each parallel branch gets its own snapshot; writes don't propagate to siblings.
		var wg sync.WaitGroup
		var mu sync.Mutex
		var firstErr error
		for _, next := range successors {
			wg.Add(1)
			go func(next GraphNode) {
				defer wg.Done()
				stepErr := e.executeNode(ctx, st, g, next, rc.Clone(), runID, workspaceID, workflowID)
				if stepErr != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = stepErr
					}
					mu.Unlock()
				}
			}(next)
		}
		wg.Wait()
		return firstErr
	}
}

// ResumeAt restores a paused workflow run at a specific node, merging additional
// context updates (e.g. variant result data) before executing forward.
//
// When the continuation carries the async node's StepID, the step is claimed
// (running -> completed) before anything runs: only the first delivery wins,
// so a duplicate or replayed job cannot execute the successors twice; it only
// repairs the run's final status if that was not saved. Continuations queued
// before step tracking existed (no StepID) execute as they always did.
func (e *Executor) ResumeAt(ctx context.Context, cont NodeContinuation, updates map[string]any) error {
	var err error
	ctx, span := tracer.Start(ctx, "workflow.resume_at", trace.WithAttributes(
		attribute.String("workflow.run_id", cont.RunID),
		attribute.String("workflow.node_id", cont.NodeID),
	))
	defer telemetry.EndSpan(span, err)

	wf, err := e.deps.Workflows.GetByID(ctx, cont.WorkspaceID, cont.WorkflowID)
	if err != nil {
		telemetry.EndSpan(span, err)
		return err
	}

	var graph Graph
	if err = json.Unmarshal([]byte(wf.Graph), &graph); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "invalid graph JSON")
		return err
	}

	rc := NewRunContext(jsonToMap(cont.ContextJSON))
	rc.Merge(updates)

	byID := nodesByID(graph.Nodes)
	targetNode, found := byID[cont.NodeID]
	if !found {
		err = fmt.Errorf("node %q not found in workflow graph", cont.NodeID)
		telemetry.EndSpan(span, err)
		return err
	}

	run, err := e.deps.Runs.GetByID(ctx, cont.RunID)
	if err != nil {
		telemetry.EndSpan(span, err)
		return err
	}

	if cont.StepID != "" {
		claimed, claimErr := e.settleDeferredStep(ctx, cont, rc, workflowRunStatusCompleted, nil)
		if claimErr != nil {
			err = claimErr
			telemetry.EndSpan(span, err)
			return err
		}
		if !claimed {
			slog.WarnContext(ctx, "workflow resume skipped: continuation already delivered",
				"run_id", cont.RunID, "node_id", cont.NodeID, "step_id", cont.StepID)
			return e.reconcileRun(ctx, wf, &graph, cont.RunID)
		}
	}
	// A failed run is final: its remaining branches are not continued.
	if run.Status == workflowRunStatusFailed {
		slog.WarnContext(ctx, "workflow resume skipped: run already failed",
			"run_id", cont.RunID, "node_id", cont.NodeID)
		return nil
	}

	// Resumed nodes are still workflow-caused mutations — carry the depth
	// so the dispatcher's recursion guard applies here too.
	ctx = WithTriggerDepth(ctx, TriggerDepthFrom(ctx)+1)
	st := &runState{}
	runErr := e.executeNode(ctx, st, &graph, targetNode, rc, cont.RunID, cont.WorkspaceID, cont.WorkflowID)

	if runErr != nil {
		span.RecordError(runErr)
		span.SetStatus(codes.Error, runErr.Error())
	}
	if persistErr := e.finishInvocation(ctx, st, wf, cont.RunID, rc, runErr); persistErr != nil && runErr == nil {
		runErr = persistErr
	}
	return runErr
}

// FailAt marks a paused workflow run as failed when the async job it was
// waiting on could not complete (e.g. a permanent OCR/AI/variant failure),
// so the run doesn't stay "running" forever. Returns cause, or the error
// that prevented recording it. No-op (returns cause) if the continuation was
// already settled or the run already failed.
func (e *Executor) FailAt(ctx context.Context, cont NodeContinuation, cause error) error {
	wf, err := e.deps.Workflows.GetByID(ctx, cont.WorkspaceID, cont.WorkflowID)
	if err != nil {
		return err
	}
	rc := NewRunContext(jsonToMap(cont.ContextJSON))
	if cont.StepID != "" {
		msg := cause.Error()
		claimed, claimErr := e.settleDeferredStep(ctx, cont, rc, workflowRunStatusFailed, &msg)
		if claimErr != nil {
			return claimErr
		}
		if !claimed {
			return cause
		}
	}
	runErr, persistErr := e.finalizeRunDetailed(ctx, wf, cont.RunID, rc, cause, finalizeGuard(cause)...)
	if persistErr != nil {
		return persistErr
	}
	return runErr
}

// settleDeferredStep claims the async node step a continuation belongs to
// and publishes its outcome. false means an earlier delivery claimed it.
func (e *Executor) settleDeferredStep(
	ctx context.Context,
	cont NodeContinuation,
	rc *RunContext,
	status string,
	errMsg *string,
) (bool, error) {
	var output *string
	if errMsg == nil {
		out := mustJSON(rc)
		output = &out
	}
	claimed, err := e.deps.Runs.SettleStep(ctx, cont.StepID, status, output, errMsg)
	if err != nil {
		return false, fmt.Errorf("settle workflow step %s: %w", cont.StepID, err)
	}
	if claimed && e.deps.Hub != nil {
		if nodeID := e.stepNodeID(ctx, cont.RunID, cont.StepID); nodeID != "" {
			msg := ""
			if errMsg != nil {
				msg = *errMsg
			}
			e.publishStepEvent(ctx, cont.WorkspaceID, rc, cont.RunID, cont.WorkflowID, nodeID, status, msg)
		}
	}
	return claimed, nil
}

func (e *Executor) stepNodeID(ctx context.Context, runID, stepID string) string {
	steps, err := e.deps.Runs.ListSteps(ctx, runID)
	if err != nil {
		return ""
	}
	for _, step := range steps {
		if step.ID == stepID {
			return step.NodeID
		}
	}
	return ""
}

// finishInvocation records the outcome of one executor invocation. A failure
// is recorded at once. A success completes the run only when no branch is
// still waiting on an async job — neither in this invocation (paused) nor in
// another one (a step still "running") — so the last branch to finish closes
// the run. Returns only the error that prevented recording the outcome; the
// run's own error stays with the caller.
func (e *Executor) finishInvocation(
	ctx context.Context,
	st *runState,
	wf repository.Workflow,
	runID string,
	rc *RunContext,
	runErr error,
) error {
	if runErr == nil {
		outstanding, err := e.hasOutstandingSteps(ctx, runID)
		if err != nil {
			return err
		}
		if st.paused.Load() || outstanding {
			_ = e.deps.Workflows.TouchLastRunAt(ctx, wf.ID)
			return nil
		}
	}
	_, persistErr := e.finalizeRunDetailed(ctx, wf, runID, rc, runErr, finalizeGuard(runErr)...)
	return persistErr
}

func (e *Executor) hasOutstandingSteps(ctx context.Context, runID string) (bool, error) {
	steps, err := e.deps.Runs.ListSteps(ctx, runID)
	if err != nil {
		return false, fmt.Errorf("list workflow run steps: %w", err)
	}
	for _, step := range steps {
		if step.Status == workflowRunStatusRunning {
			return true, nil
		}
	}
	return false, nil
}

// reconcileRun repairs the final status of a run whose branches have all
// settled but whose result was never saved (e.g. the final write failed and
// the job was redelivered). The outcome is derived from the steps the way
// executeNode decides it: a failed step without an error-port successor
// fails the run. Successors are never executed here.
func (e *Executor) reconcileRun(ctx context.Context, wf repository.Workflow, g *Graph, runID string) error {
	run, err := e.deps.Runs.GetByID(ctx, runID)
	if err != nil {
		return err
	}
	if run.Status != workflowRunStatusPending && run.Status != workflowRunStatusRunning {
		return nil
	}
	steps, err := e.deps.Runs.ListSteps(ctx, runID)
	if err != nil {
		return fmt.Errorf("list workflow run steps: %w", err)
	}
	var runErr error
	for _, step := range steps {
		switch {
		case step.Status == workflowRunStatusRunning:
			return nil // still owned by another branch
		case step.Status == workflowRunStatusFailed && runErr == nil &&
			len(g.Successors(step.NodeID, workflowRunStepErrorPort)) == 0:
			msg := "workflow step failed"
			if step.Error != nil {
				msg = *step.Error
			}
			runErr = errors.New(msg)
		}
	}
	rc := NewRunContext(jsonToMap(run.Context))
	_, persistErr := e.finalizeRunDetailed(ctx, wf, runID, rc, runErr, finalizeGuard(runErr)...)
	return persistErr
}

// finalizeGuard returns the run statuses a final write may replace. A
// failure wins over a completion (which may have been provisional, or
// written by a sibling branch) but never re-records an existing failure; a
// completion only replaces a run that has no result yet.
func finalizeGuard(runErr error) []string {
	if runErr != nil {
		return []string{workflowRunStatusPending, workflowRunStatusRunning, workflowRunStatusCompleted}
	}
	return []string{workflowRunStatusPending, workflowRunStatusRunning}
}

func (e *Executor) finalizeRun(
	ctx context.Context,
	wf repository.Workflow,
	runID string,
	rc *RunContext,
	runErr error,
) error {
	runErr, _ = e.finalizeRunDetailed(ctx, wf, runID, rc, runErr, finalizeGuard(runErr)...)
	return runErr
}

// finalizeRunDetailed persists the run's final state and reports failures.
// It returns the run error (including a failure to persist when the run
// itself succeeded) and, separately, the persistence error alone, for
// callers that must tell "the run failed" from "the result was not saved".
func (e *Executor) finalizeRunDetailed(
	ctx context.Context,
	wf repository.Workflow,
	runID string,
	rc *RunContext,
	runErr error,
	onlyIfStatusIn ...string,
) (error, error) {
	status := workflowRunStatusCompleted
	if runErr != nil {
		status = workflowRunStatusFailed
	}
	finalErr := e.deps.Runs.SetFinal(ctx, repository.SetWorkflowRunFinalParams{
		ID:          runID,
		Status:      status,
		Context:     mustJSON(rc),
		Error:       errStringPtr(runErr),
		CompletedAt: nowPtr(),

		OnlyIfStatusIn: onlyIfStatusIn,
	})
	if errors.Is(finalErr, repository.ErrRunAlreadyFinal) {
		// Another writer already recorded the result; report nothing that
		// contradicts it.
		_ = e.deps.Workflows.TouchLastRunAt(ctx, wf.ID)
		return runErr, nil
	}
	if finalErr != nil && runErr == nil {
		runErr = finalErr
	}
	_ = e.deps.Workflows.TouchLastRunAt(ctx, wf.ID)
	if runErr != nil {
		e.reportRunFailure(ctx, wf, runID, rc, runErr)
	}
	return runErr, finalErr
}

func (e *Executor) reportRunFailure(
	ctx context.Context,
	wf repository.Workflow,
	runID string,
	rc *RunContext,
	runErr error,
) {
	if e.deps.Hub != nil {
		assetID, _ := rcGetString(rc, "asset_id")
		e.deps.Hub.Publish(ctx, wf.WorkspaceID, events.WorkflowRunFailed(assetID, wf.ID, runID, runErr.Error()))
	}

	if e.deps.Audit != nil {
		if assetID, ok := rcGetString(rc, "asset_id"); ok && assetID != "" {
			e.deps.Audit.WriteAsset(ctx, audit.AssetEvent{
				WorkspaceID: wf.WorkspaceID,
				AssetID:     assetID,
				ActorType:   "system",
				EventType:   workflowRunFailedEvent,
				Payload: map[string]any{
					"workflow_id":            wf.ID,
					"workflow_name":          wf.Name,
					"run_id":                 runID,
					workflowRunStepErrorPort: runErr.Error(),
				},
			})
		}
	}

	if e.deps.Mailer != nil && wf.NotifyOnFailureEmail != "" {
		_ = e.deps.Mailer.SendWorkflowRunFailed(ctx, wf.NotifyOnFailureEmail, wf.Name, runErr.Error(), wf.WorkspaceID)
	}
}

func (e *Executor) publishStepEvent(
	ctx context.Context,
	workspaceID string,
	rc *RunContext,
	runID, workflowID, nodeID, status, errMsg string,
) {
	if e.deps.Hub == nil {
		return
	}
	assetID, _ := rcGetString(rc, "asset_id")
	ev := events.WorkflowRunStepUpdated(assetID, workflowID, runID, nodeID, status, errMsg)
	e.deps.Hub.Publish(ctx, workspaceID, ev)
}

func errStringPtr(err error) *string {
	if err == nil {
		return nil
	}
	msg := err.Error()
	return &msg
}
