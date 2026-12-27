package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/service"
	"damask/server/internal/transform"
	"damask/server/internal/variantjob"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	bytesPerMB         = 1 << 20
	maxUploadBytes     = 10 * bytesPerMB
	maxCommentLen      = 500
	variantPollWait    = 60 * time.Second
	variantPollEvery   = time.Second
	variantTypeRecipe  = "recipe"
	variantTypeFFmpeg  = "custom_ffmpeg"
	variantStatusReady = "ready"
	variantStatusFail  = "failed"
	jobStatusFailed    = "failed"
	defaultSimilar     = 20
	sniffLen           = 512
)

func (s *Server) registerTransformTools() {
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "upload_asset",
		Description: "Upload a file (base64, max 10 MB) as a new asset, or as a new version of an existing asset " +
			"when asset_id is given. If an identical file already exists the response includes duplicate_of " +
			"(or the call fails with duplicate_content when the workspace blocks duplicates).",
		Annotations: writes(),
	}, s.uploadAsset)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "create_variant",
		Description: "Create a transformed variant (resize, convert, crop, transcode, custom_ffmpeg, recipe, ...). " +
			"Give exactly one of: type+params, recipe_name (a saved or built-in recipe), or recipe (inline " +
			"recipe JSON). Waits up to 60s for the job and returns the variant with its download_url; on " +
			"timeout returns status=pending and the job_id — check again with get_asset.",
		Annotations: writes(),
	}, s.createVariant)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "generate_recipe",
		Description: "Turn a plain-language description into a validated recipe (not saved). Pass the result as " +
			"create_variant.recipe.",
		Annotations: readOnly(),
	}, s.generateRecipe)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name:        "create_share",
		Description: "Create a public share link for an asset, project or collection.",
		Annotations: writes(),
	}, s.createShare)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name:        "find_similar",
		Description: "Find visually similar images to the given image asset.",
		Annotations: readOnly(),
	}, s.findSimilar)
}

// ---- upload_asset ----

type uploadAssetIn struct {
	Filename      string `json:"filename"             jsonschema:"file name including extension"`
	ContentBase64 string `json:"content_base64"       jsonschema:"file content, base64 encoded (max 10 MB decoded)"`
	ProjectID     string `json:"project_id,omitempty" jsonschema:"project for a new asset"`
	FolderID      string `json:"folder_id,omitempty"  jsonschema:"folder for a new asset"`
	AssetID       string `json:"asset_id,omitempty"   jsonschema:"upload as a new version of this asset instead of a new asset"`
	Comment       string `json:"comment,omitempty"    jsonschema:"version comment (new versions only, max 500 chars)"`
}

type uploadAssetOut struct {
	Asset         assetCompact   `json:"asset"`
	VersionNumber *int64         `json:"version_number,omitempty"`
	DuplicateOf   *duplicateView `json:"duplicate_of,omitempty"`
}

func (s *Server) uploadAsset(ctx context.Context, _ *sdk.CallToolRequest, in uploadAssetIn) (
	*sdk.CallToolResult, uploadAssetOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, uploadAssetOut{}, err
	}
	name := filepath.Base(strings.TrimSpace(in.Filename))
	if name == "" || name == "." || name == "/" {
		return nil, uploadAssetOut{}, errors.New("filename is required")
	}
	if base64.StdEncoding.DecodedLen(len(in.ContentBase64)) > maxUploadBytes+maxUploadBytes/3 {
		return nil, uploadAssetOut{}, userErr("file exceeds the %d MB MCP upload limit", maxUploadBytes/bytesPerMB)
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		return nil, uploadAssetOut{}, errors.New("content_base64 is not valid base64")
	}
	if len(data) == 0 {
		return nil, uploadAssetOut{}, errors.New("file is empty")
	}
	if len(data) > maxUploadBytes {
		return nil, uploadAssetOut{}, userErr("file exceeds the %d MB MCP upload limit", maxUploadBytes/bytesPerMB)
	}
	if s.d.StorageSvc != nil {
		if err = s.d.StorageSvc.CheckLimit(ctx, claims.WorkspaceID, int64(len(data))); err != nil {
			return nil, uploadAssetOut{}, toolErr(err)
		}
	}

	if in.AssetID != "" {
		return s.uploadVersion(ctx, claims, in, name, data)
	}
	return s.uploadNew(ctx, claims, in, name, data)
}

func (s *Server) uploadNew(ctx context.Context, claims *auth.Claims, in uploadAssetIn, name string, data []byte) (
	*sdk.CallToolResult, uploadAssetOut, error,
) {
	ws := claims.WorkspaceID
	meta := service.UploadMeta{OriginalFilename: name, UserID: claims.UserID}
	if in.ProjectID != "" {
		if _, err := s.d.Projects.Get(ctx, ws, in.ProjectID); err != nil {
			return nil, uploadAssetOut{}, toolErr(err)
		}
		meta.ProjectID = &in.ProjectID
	}
	if in.FolderID != "" {
		if _, err := s.d.Folders.Get(ctx, ws, in.FolderID); err != nil {
			return nil, uploadAssetOut{}, toolErr(err)
		}
		meta.FolderID = &in.FolderID
	}
	meta.InheritFields = func(ctx context.Context, workspaceID, assetID, projectID, userID string) {
		if err := s.d.Fields.InheritProjectFields(ctx, workspaceID, assetID, projectID, userID); err != nil {
			slog.ErrorContext(ctx, "mcp: field inheritance", "asset_id", assetID, "error", err)
		}
	}
	a, err := s.d.Upload.Ingest(ctx, ws, bytes.NewReader(data), meta)
	if err != nil {
		return nil, uploadAssetOut{}, toolErr(err)
	}
	return nil, uploadAssetOut{Asset: s.compact(a, nil), DuplicateOf: duplicateToView(a.DuplicateOf)}, nil
}

func (s *Server) uploadVersion(ctx context.Context, claims *auth.Claims, in uploadAssetIn, name string, data []byte) (
	*sdk.CallToolResult, uploadAssetOut, error,
) {
	if len(in.Comment) > maxCommentLen {
		return nil, uploadAssetOut{}, userErr("comment must be at most %d characters", maxCommentLen)
	}
	if _, err := s.d.Assets.Get(ctx, claims.WorkspaceID, in.AssetID); err != nil {
		return nil, uploadAssetOut{}, toolErr(err)
	}
	ct := mime.TypeByExtension(filepath.Ext(name))
	if ct == "" {
		ct = http.DetectContentType(data[:min(len(data), sniffLen)])
	}
	res, err := s.d.Versions.UploadNewVersion(ctx, service.UploadAssetVersionParams{
		WorkspaceID: claims.WorkspaceID, AssetID: in.AssetID, Filename: name, ContentType: ct,
		Comment: in.Comment, UserID: claims.UserID, Reader: bytes.NewReader(data),
	})
	if err != nil {
		return nil, uploadAssetOut{}, toolErr(err)
	}
	out := uploadAssetOut{Asset: s.compact(res.Asset, nil), DuplicateOf: duplicateToView(res.Asset.DuplicateOf)}
	if res.Version != nil {
		out.VersionNumber = &res.Version.VersionNum
	}
	return nil, out, nil
}

// ---- create_variant ----

type createVariantIn struct {
	AssetID    string `json:"asset_id"              jsonschema:"asset ID"`
	Type       string `json:"type,omitempty"        jsonschema:"variant type, e.g. image_resize, image_convert, video_transcode, custom_ffmpeg, recipe"`
	Params     any    `json:"params,omitempty"      jsonschema:"type-specific parameters object (see damask://variant-capabilities)"`
	RecipeName string `json:"recipe_name,omitempty" jsonschema:"name of a saved or built-in recipe (see damask://recipes)"`
	Recipe     any    `json:"recipe,omitempty"      jsonschema:"inline recipe JSON, e.g. from generate_recipe"`
}

type createVariantOut struct {
	Status   string       `json:"status"             jsonschema:"ready, failed or pending"`
	JobID    string       `json:"job_id"`
	Variant  *variantView `json:"variant,omitempty"`
	Guidance string       `json:"guidance,omitempty"`
}

func (s *Server) createVariant(ctx context.Context, _ *sdk.CallToolRequest, in createVariantIn) (
	*sdk.CallToolResult, createVariantOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, createVariantOut{}, err
	}
	vtype, params, err := s.resolveVariantRequest(ctx, claims.WorkspaceID, in)
	if err != nil {
		return nil, createVariantOut{}, err
	}
	asset, err := s.d.Assets.Get(ctx, claims.WorkspaceID, in.AssetID)
	if err != nil {
		return nil, createVariantOut{}, toolErr(err)
	}
	res, err := s.variantCreator().Create(ctx, claims.WorkspaceID, in.AssetID, vtype, params)
	if err != nil {
		return nil, createVariantOut{}, toolErr(err)
	}

	out := createVariantOut{Status: "pending", JobID: res.JobID}
	v, status, jobErr := s.waitForVariant(ctx, claims.WorkspaceID, res)
	switch {
	case v != nil && status == variantStatusReady:
		out.Status = variantStatusReady
		view := s.variantToView(asset.ID, v)
		out.Variant = &view
	case status == variantStatusFail:
		out.Status = variantStatusFail
		out.Guidance = "The transform job failed" + jobErr + ". Check the parameters and try again."
	default:
		out.Guidance = "The job is still running. Call get_asset for this asset in a bit and look for variant " +
			res.VariantID + " with status ready."
	}
	return nil, out, nil
}

func (s *Server) resolveVariantRequest(ctx context.Context, workspaceID string, in createVariantIn) (
	string, json.RawMessage, error,
) {
	sources := 0
	for _, set := range []bool{in.Type != "", in.RecipeName != "", in.Recipe != nil} {
		if set {
			sources++
		}
	}
	if sources != 1 {
		return "", nil, errors.New("provide exactly one of: type (with params), recipe_name, recipe")
	}

	switch {
	case in.RecipeName != "":
		recipes, err := s.d.Recipes.List(ctx, workspaceID, "")
		if err != nil {
			return "", nil, toolErr(err)
		}
		for _, r := range recipes {
			if strings.EqualFold(r.Name, in.RecipeName) {
				raw, _ := json.Marshal(r.Recipe)
				return variantTypeRecipe, raw, nil
			}
		}
		return "", nil, userErr("recipe %q not found (see damask://recipes)", in.RecipeName)
	case in.Recipe != nil:
		raw, err := json.Marshal(in.Recipe)
		if err != nil {
			return "", nil, errors.New("recipe is not valid JSON")
		}
		return variantTypeRecipe, raw, nil
	}

	var raw json.RawMessage
	if in.Params != nil {
		b, err := json.Marshal(in.Params)
		if err != nil {
			return "", nil, errors.New("params is not valid JSON")
		}
		raw = b
	}
	if in.Type == variantTypeFFmpeg {
		var p struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(raw, &p)
		if strings.TrimSpace(p.Command) == "" {
			return "", nil, errors.New("command_required")
		}
		if err := transform.ValidateCustomCommand(p.Command); err != nil {
			return "", nil, fmt.Errorf("invalid_command: %w", err)
		}
	}
	return in.Type, raw, nil
}

// waitForVariant polls the variant this call's job was told to create (by ID,
// so concurrent calls never see each other's results) until it is ready, the
// job fails, the budget runs out, or the request is cancelled. On failure the
// returned string is ": <job error>" (or empty).
func (s *Server) waitForVariant(
	ctx context.Context, workspaceID string, res *variantjob.Result,
) (*service.VariantDTO, string, string) {
	deadline := time.NewTimer(variantPollWait)
	defer deadline.Stop()
	tick := time.NewTicker(variantPollEvery)
	defer tick.Stop()
	for {
		if v, err := s.d.Variants.Get(ctx, workspaceID, res.VariantID); err == nil && v != nil {
			switch v.Status {
			case variantStatusReady:
				return v, variantStatusReady, ""
			case variantStatusFail:
				return v, variantStatusFail, ""
			}
		}
		if s.d.JobStatus != nil {
			if status, msg, err := s.d.JobStatus(ctx, workspaceID, res.JobID); err == nil && status == jobStatusFailed {
				if msg != "" {
					msg = ": " + msg
				}
				return nil, variantStatusFail, msg
			}
		}

		select {
		case <-ctx.Done():
			return nil, "", ""
		case <-deadline.C:
			return nil, "", ""
		case <-tick.C:
		}
	}
}

// ---- generate_recipe ----

type generateRecipeIn struct {
	Prompt     string `json:"prompt"            jsonschema:"what the recipe should do, in plain language"`
	SourceKind string `json:"source_kind"       jsonschema:"image, video or audio"`
	Current    any    `json:"current,omitempty" jsonschema:"existing recipe JSON to modify"`
}

type generateRecipeOut struct {
	Recipe any    `json:"recipe"`
	Notes  string `json:"notes,omitempty"`
}

func (s *Server) generateRecipe(ctx context.Context, _ *sdk.CallToolRequest, in generateRecipeIn) (
	*sdk.CallToolResult, generateRecipeOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, generateRecipeOut{}, err
	}
	p := service.GenerateRecipeParams{WorkspaceID: claims.WorkspaceID, SourceKind: in.SourceKind, Prompt: in.Prompt}
	if in.Current != nil {
		p.Current, _ = json.Marshal(in.Current)
	}
	res, err := s.d.Recipes.Generate(ctx, p)
	if err != nil {
		return nil, generateRecipeOut{}, toolErr(err)
	}
	return nil, generateRecipeOut{Recipe: res.Recipe, Notes: res.Notes}, nil
}

// ---- create_share ----

type createShareIn struct {
	TargetType    string  `json:"target_type"               jsonschema:"asset, project or collection"`
	TargetID      string  `json:"target_id"                 jsonschema:"ID of the asset, project or collection"`
	Label         string  `json:"label,omitempty"           jsonschema:"label shown in the share list"`
	Password      *string `json:"password,omitempty"        jsonschema:"protect the link with this password"`
	ExpiresInDays *int    `json:"expires_in_days,omitempty" jsonschema:"expire the link after this many days"`
	AllowComments bool    `json:"allow_comments,omitempty"  jsonschema:"let visitors comment"`
	AllowDownload *bool   `json:"allow_download,omitempty"  jsonschema:"let visitors download (default true)"`
}

type createShareOut struct {
	ID            string  `json:"id"`
	PublicURL     string  `json:"public_url"`
	TargetType    string  `json:"target_type"`
	TargetID      string  `json:"target_id"`
	ExpiresAt     *string `json:"expires_at,omitempty"`
	HasPassword   bool    `json:"has_password"`
	AllowComments bool    `json:"allow_comments"`
	AllowDownload bool    `json:"allow_download"`
}

func (s *Server) createShare(ctx context.Context, _ *sdk.CallToolRequest, in createShareIn) (
	*sdk.CallToolResult, createShareOut, error,
) {
	claims, err := s.requireWrite(ctx)
	if err != nil {
		return nil, createShareOut{}, err
	}
	ws := claims.WorkspaceID
	switch in.TargetType {
	case "asset":
		_, err = s.d.Assets.Get(ctx, ws, in.TargetID)
	case "project":
		_, err = s.d.Projects.Get(ctx, ws, in.TargetID)
	case "collection":
		_, err = s.d.Collections.Get(ctx, ws, in.TargetID)
	default:
		return nil, createShareOut{}, errors.New("target_type must be one of: collection, asset, project")
	}
	if in.TargetID == "" || err != nil {
		return nil, createShareOut{}, errors.New("share target not found")
	}
	allowDownload := true
	if in.AllowDownload != nil {
		allowDownload = *in.AllowDownload
	}
	sh, err := s.d.Shares.Create(ctx, ws, service.CreateShareParams{
		CreatedBy: claims.UserID, Label: in.Label, TargetType: in.TargetType, TargetID: in.TargetID,
		Password: in.Password, ExpiresInDays: in.ExpiresInDays, AllowComments: in.AllowComments,
		AllowDownload: allowDownload,
	})
	if err != nil {
		return nil, createShareOut{}, toolErr(err)
	}
	return nil, createShareOut{
		ID: sh.ID, PublicURL: s.baseURL() + "/s/" + sh.ID, TargetType: sh.TargetType, TargetID: sh.TargetID,
		ExpiresAt: sh.ExpiresAt, HasPassword: sh.PasswordHash != nil, AllowComments: sh.AllowComments,
		AllowDownload: sh.AllowDownload,
	}, nil
}

// ---- find_similar ----

type findSimilarIn struct {
	AssetID string `json:"asset_id"        jsonschema:"image asset ID"`
	Limit   int    `json:"limit,omitempty" jsonschema:"maximum results (default 20)"`
}

type similarView struct {
	AssetID          string  `json:"asset_id"`
	OriginalFilename string  `json:"original_filename"`
	MimeType         string  `json:"mime_type"`
	ThumbnailURL     *string `json:"thumbnail_url,omitempty"`
}

type findSimilarOut struct {
	Similar    []similarView `json:"similar"`
	NotIndexed bool          `json:"not_indexed,omitempty"`
}

func (s *Server) findSimilar(ctx context.Context, _ *sdk.CallToolRequest, in findSimilarIn) (
	*sdk.CallToolResult, findSimilarOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, findSimilarOut{}, err
	}
	a, err := s.d.Assets.Get(ctx, claims.WorkspaceID, in.AssetID)
	if err != nil {
		return nil, findSimilarOut{}, toolErr(err)
	}
	if !strings.HasPrefix(a.MimeType, "image/") {
		return nil, findSimilarOut{}, errors.New("not_an_image")
	}
	out := findSimilarOut{Similar: []similarView{}}
	if a.CurrentVersionID == nil || s.d.VisualSimilarity == nil {
		out.NotIndexed = true
		return nil, out, nil
	}
	items, err := s.d.VisualSimilarity.FindSimilarEnriched(ctx, claims.WorkspaceID, *a.CurrentVersionID)
	if err != nil {
		return nil, out, toolErr(err)
	}
	limit := in.Limit
	if limit <= 0 {
		limit = defaultSimilar
	}
	for _, it := range items {
		if it.AssetID == a.ID {
			continue
		}
		if len(out.Similar) >= limit {
			break
		}
		v := similarView{AssetID: it.AssetID, OriginalFilename: it.OriginalFilename, MimeType: it.MimeType}
		if it.ThumbnailKey != nil {
			u := fmt.Sprintf("%s/api/v1/assets/%s/versions/%s/thumb", s.baseURL(), it.AssetID, it.AssetVersionID)
			v.ThumbnailURL = &u
		}
		out.Similar = append(out.Similar, v)
	}
	return nil, out, nil
}
