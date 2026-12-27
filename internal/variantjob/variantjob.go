// Package variantjob holds the "create a variant" orchestration shared by the
// REST handler and the MCP tools: validate the request, build the job payload
// and enqueue the transform job.
package variantjob

import (
	"context"
	"encoding/json"
	"fmt"

	"damask/server/internal/ai"
	"damask/server/internal/apperr"
	"damask/server/internal/jobspec"
	"damask/server/internal/queue"
	"damask/server/internal/service"
	apptelemetry "damask/server/internal/telemetry"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
)

// Error is a user-facing failure that wraps an apperr sentinel for status mapping.
type Error struct {
	Kind error
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Unwrap exposes the apperr sentinel so [errors.Is] works.
func (e *Error) Unwrap() error { return e.Kind }

// Creator enqueues variant jobs.
type Creator struct {
	Assets               service.AssetService
	Versions             service.VersionService
	Variants             service.VariantService
	Workspace            service.WorkspaceService
	Queue                queue.JobQueue
	DefaultImageModel    string
	DefaultBgRemoveModel string
}

// Result describes an enqueued variant job.
type Result struct {
	JobID string
	// VariantID is the ID the job will give the resulting variant row.
	VariantID string
	Type      string
}

// Create validates the request and enqueues a variant job for the asset's
// current version. Validation errors from VariantService.PrepareCreate
// (service.ErrInvalidVariantType, service.ErrInvalidVariantReq, ...) are
// returned unchanged so callers can map them.
func (c *Creator) Create(
	ctx context.Context,
	workspaceID, assetID, variantType string,
	params json.RawMessage,
) (*Result, error) {
	asset, err := c.Assets.Get(ctx, workspaceID, assetID)
	if err != nil {
		return nil, err
	}
	if asset.CurrentVersionID == nil {
		return nil, &Error{Kind: apperr.ErrInvalidInput, Msg: "asset has no current version"}
	}
	if rebuilding, _ := c.Assets.IsRebuildingVariants(ctx, *asset.CurrentVersionID); rebuilding {
		return nil, &Error{
			Kind: apperr.ErrConflict,
			Msg:  "variants are rebuilding — please wait for the rebuild to complete before creating new variants",
		}
	}

	currentVer, err := c.Versions.GetCurrentByAsset(ctx, assetID)
	if err != nil {
		return nil, fmt.Errorf("could not load current version: %w", err)
	}
	irStatus, err := c.Workspace.GetAIProviderKeyStatus(ctx, workspaceID, string(ai.ProviderImageRouter))
	if err != nil {
		return nil, err
	}

	prepared, err := c.Variants.PrepareCreate(ctx, service.PrepareCreateVariantParams{
		WorkspaceID:           workspaceID,
		AssetID:               assetID,
		Type:                  variantType,
		Params:                params,
		AssetMimeType:         asset.MimeType,
		ImageRouterConfigured: irStatus.KeySet,
		DefaultImageModel:     c.DefaultImageModel,
		DefaultBgRemoveModel:  c.DefaultBgRemoveModel,
	})
	if err != nil {
		return nil, err
	}

	variantID := uuid.NewString()
	payload, _ := json.Marshal(jobspec.VariantJobPayload{
		AssetID:     asset.ID,
		WorkspaceID: asset.WorkspaceID,
		VersionID:   currentVer.ID,
		VersionNum:  currentVer.VersionNum,
		VariantID:   variantID,
		StorageKey:  currentVer.StorageKey,
		MimeType:    currentVer.MimeType,
		Type:        prepared.Type,
		Params:      prepared.Params,
	})

	_, span := apptelemetry.StartSpan(ctx, "api.variants.enqueue_create",
		attribute.String("damask.workspace_id", workspaceID),
		attribute.String("damask.asset_id", assetID),
		attribute.String("damask.job.type", prepared.Type),
	)
	job, err := c.Queue.Enqueue(ctx, workspaceID, prepared.Type, string(payload))
	apptelemetry.EndSpan(span, err)
	if err != nil {
		return nil, fmt.Errorf("could not enqueue job: %w", err)
	}

	c.Variants.WriteVariantQueued(ctx, workspaceID, assetID, prepared.Type)
	return &Result{JobID: job.ID, VariantID: variantID, Type: prepared.Type}, nil
}
