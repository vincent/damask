package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	dbgen "damask/server/internal/db/gen"
	"damask/server/internal/queue"
	"damask/server/internal/telemetry"
	"damask/server/internal/transform"

	"go.opentelemetry.io/otel/attribute"
)

// parseRecipe decodes and re-validates stored recipe params against the
// source MIME type. Params are canonical when they reach a job, so this is a
// guard against stale or hand-edited rows rather than the primary validation.
func parseRecipe(params json.RawMessage, sourceMime string) (transform.Recipe, error) {
	r, err := transform.ParseRecipe(params)
	if err != nil {
		return transform.Recipe{}, err
	}
	return transform.NormalizeRecipe(r, sourceMime)
}

// recipeCanonical returns the canonical JSON of recipe params.
func recipeCanonical(_, sourceMime string, params json.RawMessage) (string, error) {
	r, err := parseRecipe(params, sourceMime)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(r)
	return string(b), err
}

// recipeBuild is the variantBuildFn for recipe variants.
func (s *JobServer) recipeBuild(
	ctx context.Context, _, sourceMime, workspaceID string, params json.RawMessage,
) (variantTransformer, error) {
	r, err := parseRecipe(params, sourceMime)
	if err != nil {
		return nil, err
	}
	out, _ := r.OutputFormat() // validated by parseRecipe
	isImage := transform.SourceKind(sourceMime) == transform.FormatKindImage
	if !isImage && !s.trf.FFmpegAvailable() {
		return nil, errors.New("ffmpeg not found in PATH")
	}

	var wmKey string
	if st, ok := r.Step(transform.RecipeOpWatermark); ok {
		if st.WatermarkAssetID == "" {
			return nil, errors.New("watermark asset id is required")
		}
		wm, wmErr := s.queries.GetAssetByID(ctx, dbgen.GetAssetByIDParams{
			ID:          st.WatermarkAssetID,
			WorkspaceID: workspaceID,
		})
		if wmErr != nil {
			return nil, fmt.Errorf("get watermark asset: %w", wmErr)
		}
		wmKey = wm.StorageKey
	}

	return func(ctx context.Context, sourceKey string) (data []byte, contentType string, err error) {
		ctx, span := telemetry.StartBackgroundSpan(ctx, "variant.transform",
			attribute.String("damask.variant_type", queue.JobTypeRecipe),
			attribute.String("damask.recipe.output_format", out.ID),
		)
		defer func() { telemetry.EndSpan(span, err) }()

		rc, err := s.storage.Get(ctx, sourceKey)
		if err != nil {
			return nil, "", fmt.Errorf("get file: %w", err)
		}
		defer rc.Close()

		var wm io.Reader // stays a nil interface when there is no watermark step
		if wmKey != "" {
			wmRC, wmErr := s.storage.Get(ctx, wmKey)
			if wmErr != nil {
				return nil, "", fmt.Errorf("get watermark file: %w", wmErr)
			}
			defer wmRC.Close()
			wm = wmRC
		}

		if isImage {
			return s.trf.ImageRecipe(rc, wm, r)
		}

		srcPath, cleanSrc, err := writeToTempFile(ctx, rc, filepath.Ext(sourceKey))
		if err != nil {
			return nil, "", fmt.Errorf("write src temp: %w", err)
		}
		defer cleanSrc()
		dstPath := srcPath + "_recipe" + out.Ext
		defer os.Remove(dstPath)

		if err = s.trf.MediaRecipe(ctx, srcPath, sourceMime, dstPath, wm, r); err != nil {
			return nil, "", fmt.Errorf("recipe: %w", err)
		}
		data, err = os.ReadFile(dstPath)
		if err != nil {
			return nil, "", fmt.Errorf("read output: %w", err)
		}
		return data, out.Mime, nil
	}, nil
}
