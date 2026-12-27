package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"damask/server/internal/db"
	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	"damask/server/internal/variantkey"
)

// RebuildVariantsPayload is the job payload for rebuild_variants.
type RebuildVariantsPayload struct {
	AssetID         string `json:"asset_id"`
	NewVersionID    string `json:"new_version_id"`
	SourceVersionID string `json:"source_version_id"` // version whose variant params to copy
}

// CanonicalParamsHash returns the 8-char params hash used in variant storage
// keys. See variantkey.ParamsHash.
func CanonicalParamsHash(paramsJSON string) string {
	return variantkey.ParamsHash(paramsJSON)
}

// jobRebuildVariants copies all non-manual variant definitions from
// source_version_id and recreates them against new_version_id.
// The job is idempotent: GetVariantByTypeAndParams guards against duplicates.
func (s *JobServer) jobRebuildVariants(ctx context.Context, job dbgen.Job) error {
	var p RebuildVariantsPayload
	if err := json.Unmarshal([]byte(job.Payload), &p); err != nil {
		return fmt.Errorf("parse payload: %w", err)
	}

	// Load the new version to get storage key, mime, workspace, version num.
	newVer, err := s.queries.GetVersionByIDUnchecked(ctx, p.NewVersionID)
	if errors.Is(err, db.ErrNoRows) {
		return queue.Permanent(fmt.Errorf("version %s not found in workspace %s", p.NewVersionID, job.WorkspaceID))
	}
	if err != nil {
		return fmt.Errorf("load new version: %w", err)
	}
	if newVer.WorkspaceID != job.WorkspaceID {
		return queue.Permanent(fmt.Errorf("version %s not found in workspace %s", p.NewVersionID, job.WorkspaceID))
	}
	srcVer, err := s.queries.GetVersionByIDUnchecked(ctx, p.SourceVersionID)
	if errors.Is(err, db.ErrNoRows) {
		return queue.Permanent(fmt.Errorf("version %s not found in workspace %s", p.SourceVersionID, job.WorkspaceID))
	}
	if err != nil {
		return fmt.Errorf("load source version: %w", err)
	}
	if srcVer.WorkspaceID != job.WorkspaceID {
		return queue.Permanent(fmt.Errorf("version %s not found in workspace %s", p.SourceVersionID, job.WorkspaceID))
	}

	// Copy variant params from the source version (manual excluded by query).
	specs, err := s.queries.CopyVariantParamsByVersion(ctx, p.SourceVersionID)
	if err != nil {
		return fmt.Errorf("copy variant params: %w", err)
	}
	if len(specs) == 0 {
		return nil // nothing to rebuild
	}

	for _, spec := range specs {
		paramsStr := "{}"
		if spec.TransformParams != nil {
			paramsStr = *spec.TransformParams
		}
		paramsHash := CanonicalParamsHash(paramsStr)

		// Idempotency guard: skip if already rebuilt.
		canonicalParams := paramsStr
		_, lookupErr := s.queries.GetVariantByTypeAndParams(ctx, dbgen.GetVariantByTypeAndParamsParams{
			AssetVersionID:  p.NewVersionID,
			Type:            spec.Type,
			TransformParams: &canonicalParams,
		})
		if lookupErr == nil {
			// Already exists.
			continue
		}
		if !errors.Is(lookupErr, db.ErrNoRows) {
			slog.ErrorContext(
				ctx,
				"rebuild-variants: dedup check",
				"version_id",
				p.NewVersionID,
				"type",
				spec.Type,
				"error",
				lookupErr,
			)
			continue
		}

		if e := s.rebuildVariant(ctx, newVer, spec.Type, paramsStr, paramsHash); e != nil {
			slog.ErrorContext(
				ctx,
				"rebuild-variants: variant failed",
				"version_id",
				p.NewVersionID,
				"type",
				spec.Type,
				"error",
				e,
			)
			// Continue with remaining variants even if one fails.
		}
	}

	return nil
}
