package reposqlc_test

import (
	"errors"
	"testing"

	"damask/server/internal/apperr"
	reposqlc "damask/server/internal/repository/sqlc"
	"damask/server/internal/testdb"
	"damask/server/internal/testdb/fx"
)

const versionUploaded = "trigger.version_uploaded"

func TestFindCoveringWorkflowPriority(t *testing.T) {
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_workspace", WorkspaceID: "ws_1", Name: "Workspace", TriggerType: versionUploaded,
	})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_project", WorkspaceID: "ws_1", Name: "Project", TriggerType: versionUploaded,
		TriggerConfig: `{"project_id":"prj_1"}`,
	})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_folder", WorkspaceID: "ws_1", Name: "Folder", TriggerType: versionUploaded,
		TriggerConfig: `{"folder_id":"fld_1"}`,
	})
	repo := reposqlc.NewWorkflowRepo(d)

	got, err := repo.FindCoveringWorkflow(t.Context(), "ws_1", "", "prj_1", "fld_1")
	if err != nil {
		t.Fatalf("FindCoveringWorkflow() unexpected error: %v", err)
	}
	if got.ID != "wf_folder" {
		t.Fatalf("expected folder workflow, got %q", got.ID)
	}

	// Without a matching folder the project scope wins over the workspace-wide one.
	got, err = repo.FindCoveringWorkflow(t.Context(), "ws_1", "", "prj_1", "fld_other")
	if err != nil {
		t.Fatalf("FindCoveringWorkflow() unexpected error: %v", err)
	}
	if got.ID != "wf_project" {
		t.Fatalf("expected project workflow, got %q", got.ID)
	}

	// With no scope match at all, the workspace-wide workflow covers the asset.
	got, err = repo.FindCoveringWorkflow(t.Context(), "ws_1", "", "prj_other", "fld_other")
	if err != nil {
		t.Fatalf("FindCoveringWorkflow() unexpected error: %v", err)
	}
	if got.ID != "wf_workspace" {
		t.Fatalf("expected workspace workflow, got %q", got.ID)
	}
}

func TestFindCoveringWorkflowIgnoresDisabledWrongScopeAndWorkspace(t *testing.T) {
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_2"})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_disabled", WorkspaceID: "ws_1", Disabled: true, TriggerType: versionUploaded,
	})
	fx.Workflow(t, d, fx.WorkflowOpts{ID: "wf_wrong_trigger", WorkspaceID: "ws_1", TriggerType: "trigger.manual"})
	fx.Workflow(t, d, fx.WorkflowOpts{ID: "wf_other_ws", WorkspaceID: "ws_2", TriggerType: versionUploaded})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_other_project", WorkspaceID: "ws_1", TriggerType: versionUploaded,
		TriggerConfig: `{"project_id":"prj_2"}`,
	})

	_, err := reposqlc.NewWorkflowRepo(d).FindCoveringWorkflow(t.Context(), "ws_1", "", "prj_1", "fld_1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}

func TestFindCoveringWorkflowAssetScopeBeatsFolder(t *testing.T) {
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_folder", WorkspaceID: "ws_1", Name: "Folder", TriggerType: versionUploaded,
		TriggerConfig: `{"folder_id":"fld_1"}`,
	})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_asset", WorkspaceID: "ws_1", Name: "Asset", TriggerType: versionUploaded,
		TriggerConfig: `{"asset_id":"ast_1"}`,
	})

	got, err := reposqlc.NewWorkflowRepo(d).FindCoveringWorkflow(t.Context(), "ws_1", "ast_1", "prj_1", "fld_1")
	if err != nil {
		t.Fatalf("FindCoveringWorkflow() unexpected error: %v", err)
	}
	if got.ID != "wf_asset" {
		t.Fatalf("expected asset workflow, got %q", got.ID)
	}
}

func TestFindCoveringWorkflowAssetScopeNotMatchedForOtherAsset(t *testing.T) {
	d := testdb.New(t)
	fx.Workspace(t, d, fx.WorkspaceOpts{ID: "ws_1"})
	fx.Workflow(t, d, fx.WorkflowOpts{
		ID: "wf_asset", WorkspaceID: "ws_1", Name: "Asset", TriggerType: versionUploaded,
		TriggerConfig: `{"asset_id":"ast_1"}`,
	})

	_, err := reposqlc.NewWorkflowRepo(d).FindCoveringWorkflow(t.Context(), "ws_1", "ast_2", "prj_1", "fld_1")
	if !errors.Is(err, apperr.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for different asset, got %v", err)
	}
}
