package mcp

import (
	"context"
	"errors"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/service"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	runKindWorkflow  = "workflow"
	runKindPublish   = "publish"
	activityMaxLimit = 200
	activityDefault  = 50
)

func (s *Server) registerAutomateTools() {
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "run_workflow",
		Description: "Without workflow_id: list workflows. With workflow_id: trigger a manual run, optionally on " +
			"one or more assets (asset_ids). Returns run IDs for get_run_status. Authoring workflows is not " +
			"available through MCP.",
		Annotations: writes(),
	}, s.runWorkflow)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "get_run_status",
		Description: "Poll the status of a workflow run (kind=workflow, target_id=workflow ID) or a publish run " +
			"(kind=publish, target_id=publish target ID).",
		Annotations: readOnly(),
	}, s.getRunStatus)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "publish",
		Description: "Without target_id: list publish targets. With target_id: start a run of that existing " +
			"target (targets are configured in the Damask UI). Returns the run for get_run_status.",
		Annotations: writes(),
	}, s.publish)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "get_activity",
		Description: "Recent workspace activity (uploads, edits, tags, runs, ...), newest first. Use it to verify " +
			"that your own writes happened.",
		Annotations: readOnly(),
	}, s.getActivity)
}

// ---- run_workflow ----

type runWorkflowIn struct {
	WorkflowID string   `json:"workflow_id,omitempty" jsonschema:"workflow to run; omit to list workflows"`
	AssetIDs   []string `json:"asset_ids,omitempty"   jsonschema:"assets to run on (max 500); omit for a run without an asset"`
}

type workflowView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	TriggerType string `json:"trigger_type"`
}

type runWorkflowOut struct {
	Workflows []workflowView `json:"workflows,omitempty"`
	RunIDs    []string       `json:"run_ids,omitempty"`
	Message   string         `json:"message,omitempty"`
}

func (s *Server) runWorkflow(ctx context.Context, _ *sdk.CallToolRequest, in runWorkflowIn) (
	*sdk.CallToolResult, runWorkflowOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, runWorkflowOut{}, err
	}
	ws := claims.WorkspaceID

	if in.WorkflowID == "" {
		list, lErr := s.d.Workflows.List(ctx, ws, service.ListWorkflowsParams{})
		if lErr != nil {
			return nil, runWorkflowOut{}, toolErr(lErr)
		}
		out := runWorkflowOut{Workflows: make([]workflowView, len(list))}
		for i, w := range list {
			out.Workflows[i] = workflowView{
				ID: w.ID, Name: w.Name, Description: w.Description, Enabled: w.Enabled, TriggerType: w.TriggerType,
			}
		}
		return nil, out, nil
	}

	if len(in.AssetIDs) > maxBulkAssets {
		return nil, runWorkflowOut{}, userErr("at most %d assets per call", maxBulkAssets)
	}
	if len(in.AssetIDs) > 1 {
		if _, err = s.requireRole(ctx, auth.Editor); err != nil {
			return nil, runWorkflowOut{}, err
		}
		ids, tErr := s.d.Workflows.TriggerManualBulk(ctx, ws, in.WorkflowID, in.AssetIDs)
		out := runWorkflowOut{RunIDs: ids}
		if tErr != nil {
			if len(ids) == 0 {
				return nil, out, toolErr(tErr)
			}
			out.Message = "partial success: " + errorMessage(tErr)
		}
		return nil, out, nil
	}

	// Single (or no) asset: the REST API requires the owner role here.
	if _, err = s.requireRole(ctx, auth.Owner); err != nil {
		return nil, runWorkflowOut{}, err
	}
	assetID := ""
	if len(in.AssetIDs) == 1 {
		assetID = in.AssetIDs[0]
	}
	runID, err := s.d.Workflows.TriggerManual(ctx, ws, in.WorkflowID, assetID)
	if err != nil {
		return nil, runWorkflowOut{}, toolErr(err)
	}
	return nil, runWorkflowOut{RunIDs: []string{runID}}, nil
}

// ---- get_run_status ----

type getRunStatusIn struct {
	Kind     string `json:"kind"      jsonschema:"workflow or publish"`
	TargetID string `json:"target_id" jsonschema:"workflow ID (kind=workflow) or publish target ID (kind=publish)"`
	RunID    string `json:"run_id"    jsonschema:"run ID"`
}

type runStepView struct {
	NodeID   string  `json:"node_id"`
	NodeType string  `json:"node_type"`
	Status   string  `json:"status"`
	Attempt  int     `json:"attempt"`
	Error    *string `json:"error,omitempty"`
}

type runStatusOut struct {
	Kind        string        `json:"kind"`
	RunID       string        `json:"run_id"`
	Status      string        `json:"status"`
	Error       *string       `json:"error,omitempty"`
	StartedAt   *time.Time    `json:"started_at,omitempty"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	Steps       []runStepView `json:"steps,omitempty"`
	Counts      *countsView   `json:"counts,omitempty"`
}

var errRunNotFound = errors.New("not found: run")

func (s *Server) getRunStatus(ctx context.Context, _ *sdk.CallToolRequest, in getRunStatusIn) (
	*sdk.CallToolResult, runStatusOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, runStatusOut{}, err
	}
	switch in.Kind {
	case runKindWorkflow:
		run, gErr := s.d.Workflows.GetRun(ctx, claims.WorkspaceID, in.RunID)
		if gErr != nil {
			return nil, runStatusOut{}, toolErr(gErr)
		}
		if run.WorkflowID != in.TargetID {
			return nil, runStatusOut{}, errRunNotFound
		}
		out := runStatusOut{
			Kind: runKindWorkflow, RunID: run.ID, Status: run.Status, Error: run.Error,
			StartedAt: run.StartedAt, CompletedAt: run.CompletedAt,
		}
		for _, st := range run.Steps {
			out.Steps = append(out.Steps, runStepView{
				NodeID: st.NodeID, NodeType: st.NodeType, Status: st.Status, Attempt: st.Attempt, Error: st.Error,
			})
		}
		return nil, out, nil
	case runKindPublish:
		run, gErr := s.d.Publish.GetRun(ctx, claims.WorkspaceID, in.RunID)
		if gErr != nil {
			return nil, runStatusOut{}, toolErr(gErr)
		}
		if run.PublishTargetID != in.TargetID {
			return nil, runStatusOut{}, errRunNotFound
		}
		return nil, publishRunOut(run), nil
	default:
		return nil, runStatusOut{}, errors.New("kind must be workflow or publish")
	}
}

type countsView struct {
	Total   int64 `json:"total"`
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
	Skipped int64 `json:"skipped"`
	Deleted int64 `json:"deleted"`
	Failed  int64 `json:"failed"`
}

func publishRunOut(run *service.PublishRunDTO) runStatusOut {
	c := run.Counts
	counts := countsView{
		Total: c.Total, Created: c.Created, Updated: c.Updated, Skipped: c.Skipped, Deleted: c.Deleted,
		Failed: c.Failed,
	}
	return runStatusOut{
		Kind: runKindPublish, RunID: run.ID, Status: run.Status, Error: run.Error,
		StartedAt: run.StartedAt, CompletedAt: run.CompletedAt, Counts: &counts,
	}
}

// ---- publish ----

type publishIn struct {
	TargetID string `json:"target_id,omitempty" jsonschema:"publish target to run; omit to list targets"`
}

type publishTargetView struct {
	ID            string     `json:"id"`
	ProjectID     string     `json:"project_id"`
	Label         string     `json:"label"`
	TargetType    string     `json:"target_type"`
	Enabled       bool       `json:"enabled"`
	LastRunAt     *time.Time `json:"last_run_at,omitempty"`
	LastRunStatus *string    `json:"last_run_status,omitempty"`
	LastError     *string    `json:"last_error,omitempty"`
}

type publishOut struct {
	Targets []publishTargetView `json:"targets,omitempty"`
	Run     *runStatusOut       `json:"run,omitempty"`
}

func (s *Server) publish(ctx context.Context, _ *sdk.CallToolRequest, in publishIn) (
	*sdk.CallToolResult, publishOut, error,
) {
	if in.TargetID == "" {
		claims, err := principal(ctx)
		if err != nil {
			return nil, publishOut{}, err
		}
		list, err := s.d.Publish.List(ctx, claims.WorkspaceID)
		if err != nil {
			return nil, publishOut{}, toolErr(err)
		}
		out := publishOut{Targets: make([]publishTargetView, len(list))}
		for i, t := range list {
			out.Targets[i] = publishTargetView{
				ID: t.ID, ProjectID: t.ProjectID, Label: t.Label, TargetType: t.TargetType, Enabled: t.Enabled,
				LastRunAt: t.LastRunAt, LastRunStatus: t.LastRunStatus, LastError: t.LastError,
			}
		}
		return nil, out, nil
	}

	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, publishOut{}, err
	}
	run, err := s.d.Publish.Trigger(ctx, claims.WorkspaceID, claims.UserID, in.TargetID)
	if err != nil {
		return nil, publishOut{}, toolErr(err)
	}
	r := publishRunOut(run)
	return nil, publishOut{Run: &r}, nil
}

// ---- get_activity ----

type getActivityIn struct {
	Limit  int64    `json:"limit,omitempty"   jsonschema:"1-200 (default 50)"`
	Cursor string   `json:"cursor,omitempty"  jsonschema:"next_cursor from the previous page"`
	Types  []string `json:"types,omitempty"   jsonschema:"only these event types"`
	UserID string   `json:"user_id,omitempty" jsonschema:"only events by this user"`
}

func (s *Server) getActivity(ctx context.Context, _ *sdk.CallToolRequest, in getActivityIn) (
	*sdk.CallToolResult, *service.ActivityListDTO, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, nil, err
	}
	limit := in.Limit
	if limit < 1 || limit > activityMaxLimit {
		limit = activityDefault
	}
	res, err := s.d.AuditLog.ListWorkspaceActivity(ctx, service.ListWorkspaceActivityParams{
		WorkspaceID: claims.WorkspaceID, Limit: limit, Cursor: in.Cursor, UserID: in.UserID, Types: in.Types,
	})
	if err != nil {
		return nil, nil, toolErr(err)
	}
	return nil, res, nil
}
