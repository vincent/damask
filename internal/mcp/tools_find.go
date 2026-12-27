package mcp

import (
	"context"
	"errors"
	"io"
	"strings"

	"damask/server/internal/assetquery"
	"damask/server/internal/auth"
	"damask/server/internal/service"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	maxBulkAssets        = 500
	bulkPreviewThreshold = 10
	maxThumbBytes        = 2 << 20
	tagModeAdd           = "add"
	tagModeRemove        = "remove"
	folderRootToken      = "root"
	projectNoneToken     = "none"
)

func (s *Server) registerFindTools() {
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "list_projects",
		Description: "List all projects with their folder tree and asset counts. " +
			"Call this first to learn project_id / folder_id values for other tools.",
		Annotations: readOnly(),
	}, s.listProjects)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "search_assets",
		Description: "Search the asset library (full-text q, tags, mime prefix, folder, project, custom field " +
			"filters, sort). Returns compact records and a next_cursor for paging. Field filters cannot be " +
			"combined with the other filters.",
		Annotations: readOnly(),
	}, s.searchAssets)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "get_asset",
		Description: "Full detail for one asset: metadata, tags, custom field values and variants. " +
			"Set include_thumbnail to receive the thumbnail as an image.",
		Annotations: readOnly(),
	}, s.getAsset)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name:        "tag_assets",
		Description: "Add or remove one tag on up to 500 assets.",
		Annotations: writes(),
	}, s.tagAssets)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "update_asset_fields",
		Description: "Set (or clear, with a null value) custom field values on one or more assets. When more " +
			"than 10 assets are affected the first call returns an overwrite preview instead of writing; " +
			"repeat the call with confirm=true to apply.",
		Annotations: writes(),
	}, s.updateAssetFields)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name: "move_assets",
		Description: "Move assets to a project and/or folder. project_id: a project ID, or \"none\" to unassign. " +
			"folder_id: a folder ID, or \"root\" for no folder.",
		Annotations: writes(),
	}, s.moveAssets)
	sdk.AddTool(s.sdk, &sdk.Tool{
		Name:        "rename_asset",
		Description: "Rename an asset. The file extension is preserved.",
		Annotations: writes(),
	}, s.renameAsset)
}

// ---- list_projects ----

type listProjectsIn struct{}

type projectView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Description *string       `json:"description,omitempty"`
	AssetCount  int64         `json:"asset_count"`
	Folders     []*folderView `json:"folders"`
}

type listProjectsOut struct {
	Projects []projectView `json:"projects"`
}

func (s *Server) listProjects(ctx context.Context, _ *sdk.CallToolRequest, _ listProjectsIn) (
	*sdk.CallToolResult, listProjectsOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, listProjectsOut{}, err
	}
	projects, err := s.d.Projects.List(ctx, claims.WorkspaceID)
	if err != nil {
		return nil, listProjectsOut{}, toolErr(err)
	}
	out := listProjectsOut{Projects: make([]projectView, 0, len(projects))}
	for _, p := range projects {
		tree, treeErr := s.d.Folders.ListTree(ctx, claims.WorkspaceID, p.ID)
		if treeErr != nil {
			return nil, out, toolErr(treeErr)
		}
		folders := flattenFolders(tree)
		out.Projects = append(out.Projects, projectView{
			ID: p.ID, Name: p.Name, Description: p.Description, AssetCount: p.AssetCount, Folders: folders,
		})
	}
	return nil, out, nil
}

// ---- search_assets ----

type fieldFilterIn struct {
	Key   string `json:"key"          jsonschema:"custom field key"`
	Op    string `json:"op,omitempty" jsonschema:"eq (default), lt, lte, gt, gte, contains or starts_with"`
	Value string `json:"value"        jsonschema:"value to compare against"`
}

type searchAssetsIn struct {
	Q         string          `json:"q,omitempty"          jsonschema:"full-text query over filenames and custom field text"`
	Tags      []string        `json:"tags,omitempty"       jsonschema:"assets must have ALL of these tags"`
	Mime      string          `json:"mime,omitempty"       jsonschema:"MIME type prefix, e.g. image/ or video/mp4"`
	FolderID  string          `json:"folder_id,omitempty"  jsonschema:"folder ID, or root (requires project_id)"`
	ProjectID string          `json:"project_id,omitempty" jsonschema:"project ID"`
	Fields    []fieldFilterIn `json:"fields,omitempty"     jsonschema:"custom field filters (max 5); cannot be combined with other filters"`
	Sort      string          `json:"sort,omitempty"       jsonschema:"created_at_desc (default), created_at_asc, size_asc, size_desc, id_asc, id_desc, taken_at, taken_at_desc"`
	Limit     int64           `json:"limit,omitempty"      jsonschema:"page size 1-100 (default 50)"`
	Cursor    string          `json:"cursor,omitempty"     jsonschema:"next_cursor from the previous page"`
}

type searchAssetsOut struct {
	Assets     []assetCompact `json:"assets"`
	NextCursor *string        `json:"next_cursor,omitempty"`
}

func (s *Server) searchAssets(ctx context.Context, _ *sdk.CallToolRequest, in searchAssetsIn) (
	*sdk.CallToolResult, searchAssetsOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, searchAssetsOut{}, err
	}
	limit := assetquery.ClampLimit(in.Limit)

	var (
		assets    []*service.AssetDTO
		sortField string
	)
	if len(in.Fields) > 0 {
		assets, err = s.searchByFields(ctx, claims.WorkspaceID, in, limit)
		sortField = assetquery.CreatedAtField
	} else {
		assets, sortField, err = s.searchByQuery(ctx, claims.WorkspaceID, in, limit)
	}
	if err != nil {
		return nil, searchAssetsOut{}, err
	}

	ids := make([]string, len(assets))
	for i, a := range assets {
		ids[i] = a.ID
	}
	tagsByAsset, _ := s.d.Tags.BatchTagsForAssets(ctx, ids)

	out := searchAssetsOut{Assets: make([]assetCompact, len(assets))}
	for i, a := range assets {
		out.Assets[i] = s.compact(a, tagsByAsset[a.ID])
	}
	out.NextCursor = assetquery.NextCursor(assets, limit, sortField)
	return nil, out, nil
}

func (s *Server) searchByFields(
	ctx context.Context, workspaceID string, in searchAssetsIn, limit int64,
) ([]*service.AssetDTO, error) {
	if in.Q != "" || len(in.Tags) > 0 || in.Mime != "" || in.FolderID != "" || in.ProjectID != "" || in.Sort != "" {
		return nil, userErr("fields filters cannot be combined with q, tags, mime, " +
			"folder_id, project_id or sort; apply those by filtering the results instead")
	}
	filters := make([]service.FieldFilter, len(in.Fields))
	for i, f := range in.Fields {
		filters[i] = service.FieldFilter{Key: f.Key, Operator: f.Op, Value: f.Value}
	}
	filters, err := assetquery.BuildFieldFilters(filters)
	if err != nil {
		return nil, err
	}
	p := service.ListAssetsByFieldsParams{WorkspaceID: workspaceID, FieldFilters: filters, Limit: limit}
	if in.Cursor != "" {
		if cv, cvErr := assetquery.DecodeCursor(in.Cursor); cvErr == nil {
			p.CursorAt, p.CursorID = &cv.Value, &cv.ID
		}
	}
	assets, err := s.d.Assets.ListByFields(ctx, p)
	return assets, toolErr(err)
}

func (s *Server) searchByQuery(
	ctx context.Context, workspaceID string, in searchAssetsIn, limit int64,
) ([]*service.AssetDTO, string, error) {
	lp, err := assetquery.Build(workspaceID, assetquery.Input{
		Q: in.Q, Tags: strings.Join(in.Tags, ","), FolderID: in.FolderID, ProjectID: in.ProjectID,
		Mime: in.Mime, Sort: in.Sort, Cursor: in.Cursor,
	}, limit)
	if err != nil {
		return nil, "", err
	}
	assets, err := s.d.Assets.List(ctx, lp)
	return assets, lp.SortField, toolErr(err)
}

// ---- get_asset ----

type getAssetIn struct {
	AssetID          string `json:"asset_id"                    jsonschema:"asset ID"`
	IncludeThumbnail bool   `json:"include_thumbnail,omitempty" jsonschema:"also return the thumbnail as an image content block"`
}

type getAssetOut struct {
	Asset              assetDetail      `json:"asset"`
	Fields             []fieldValueView `json:"fields"`
	Variants           []variantView    `json:"variants"`
	RebuildingVariants bool             `json:"rebuilding_variants"`
	DuplicateOf        *duplicateView   `json:"duplicate_of,omitempty"`
}

func (s *Server) getAsset(ctx context.Context, _ *sdk.CallToolRequest, in getAssetIn) (
	*sdk.CallToolResult, getAssetOut, error,
) {
	claims, err := principal(ctx)
	if err != nil {
		return nil, getAssetOut{}, err
	}
	a, err := s.d.Assets.Get(ctx, claims.WorkspaceID, in.AssetID)
	if err != nil {
		return nil, getAssetOut{}, toolErr(err)
	}

	var tagNames []string
	if tags, tErr := s.d.Tags.ListForAsset(ctx, a.ID); tErr == nil {
		for _, t := range tags {
			tagNames = append(tagNames, t.Name)
		}
	}
	versions, _ := s.d.Assets.CountVersionsByAsset(ctx, a.ID)

	out := getAssetOut{
		Asset: assetDetail{
			assetCompact: s.compact(a, tagNames), ProjectID: a.ProjectID, FolderID: a.FolderID,
			Width: a.Width, Height: a.Height, VersionCount: versions, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
		},
		Fields:      []fieldValueView{},
		Variants:    []variantView{},
		DuplicateOf: duplicateToView(a.DuplicateOf),
	}

	if values, fErr := s.d.AssetFields.GetValues(ctx, claims.WorkspaceID, a.ID); fErr == nil {
		for _, v := range values {
			out.Fields = append(out.Fields, fieldValueView{
				FieldID: v.FieldID, Key: v.FieldKey, Name: v.FieldName, Type: v.FieldType, Value: v.Value,
			})
		}
	}
	vars, err := s.listVariants(ctx, claims.WorkspaceID, a)
	if err != nil {
		return nil, out, toolErr(err)
	}
	for _, v := range vars {
		out.Variants = append(out.Variants, s.variantToView(a.ID, v))
	}
	if a.CurrentVersionID != nil {
		out.RebuildingVariants, _ = s.d.Assets.IsRebuildingVariants(ctx, *a.CurrentVersionID)
	}

	if !in.IncludeThumbnail || a.ThumbnailKey == nil {
		return nil, out, nil
	}
	img, ok := s.readThumbnail(ctx, *a.ThumbnailKey, a.ThumbnailContentType)
	if !ok {
		return nil, out, nil
	}
	return textResult(out, img), out, nil
}

func (s *Server) readThumbnail(ctx context.Context, key, contentType string) (*sdk.ImageContent, bool) {
	rc, err := s.d.Storage.Get(ctx, key)
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, maxThumbBytes+1))
	if err != nil || len(data) > maxThumbBytes {
		return nil, false
	}
	if contentType == "" {
		contentType = "image/jpeg"
	}
	return &sdk.ImageContent{Data: data, MIMEType: contentType}, true
}

func (s *Server) listVariants(ctx context.Context, workspaceID string, a *service.AssetDTO) (
	[]*service.VariantDTO, error,
) {
	p := service.ListVariantsParams{WorkspaceID: workspaceID, AssetID: a.ID}
	if a.ProjectID != nil {
		p.AssetProjectID = *a.ProjectID
	}
	if a.FolderID != nil {
		p.AssetFolderID = *a.FolderID
	}
	res, err := s.d.Variants.List(ctx, p)
	if err != nil {
		return nil, err
	}
	return res.Variants, nil
}

// ---- tag_assets ----

type tagAssetsIn struct {
	AssetIDs []string `json:"asset_ids"      jsonschema:"assets to modify (max 500)"`
	Tag      string   `json:"tag"            jsonschema:"tag name"`
	Mode     string   `json:"mode,omitempty" jsonschema:"add (default) or remove"`
}

type tagAssetsOut struct {
	Tag        string `json:"tag"`
	Mode       string `json:"mode"`
	AssetCount int    `json:"asset_count"`
}

func (s *Server) tagAssets(ctx context.Context, _ *sdk.CallToolRequest, in tagAssetsIn) (
	*sdk.CallToolResult, tagAssetsOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, tagAssetsOut{}, err
	}
	if err = checkAssetIDs(in.AssetIDs); err != nil {
		return nil, tagAssetsOut{}, err
	}
	tag := strings.ToLower(strings.TrimSpace(in.Tag))
	if tag == "" {
		return nil, tagAssetsOut{}, errors.New("tag is required")
	}
	mode := in.Mode
	switch mode {
	case "", tagModeAdd:
		mode = tagModeAdd
		err = s.d.Assets.BulkSetTag(ctx, claims.WorkspaceID, tag, in.AssetIDs)
	case tagModeRemove:
		err = s.d.Assets.BulkRemoveTag(ctx, claims.WorkspaceID, tag, in.AssetIDs)
	default:
		return nil, tagAssetsOut{}, errors.New("mode must be add or remove")
	}
	if err != nil {
		return nil, tagAssetsOut{}, toolErr(err)
	}
	return nil, tagAssetsOut{Tag: tag, Mode: mode, AssetCount: len(in.AssetIDs)}, nil
}

func checkAssetIDs(ids []string) error {
	if len(ids) == 0 {
		return errors.New("asset_ids is required")
	}
	if len(ids) > maxBulkAssets {
		return userErr("at most %d assets per call", maxBulkAssets)
	}
	return nil
}

// ---- update_asset_fields ----

type fieldUpdateIn struct {
	FieldKey string `json:"field_key,omitempty" jsonschema:"field key (see damask://field-definitions); or use field_id"`
	FieldID  string `json:"field_id,omitempty"  jsonschema:"field definition ID"`
	Value    any    `json:"value"               jsonschema:"new value; null clears the field"`
}

type updateAssetFieldsIn struct {
	AssetIDs []string        `json:"asset_ids"         jsonschema:"assets to update (max 500)"`
	Fields   []fieldUpdateIn `json:"fields"            jsonschema:"field values to set"`
	Confirm  bool            `json:"confirm,omitempty" jsonschema:"apply even when more than 10 assets are affected, after reviewing the preview"`
}

type previewEntryView struct {
	FieldID         string   `json:"field_id"`
	FieldName       string   `json:"field_name"`
	AssetsWithValue int      `json:"assets_with_value"`
	DistinctValues  []string `json:"distinct_values"`
}

type updateAssetFieldsOut struct {
	Applied bool               `json:"applied"`
	Updated int64              `json:"updated"`
	Cleared int64              `json:"cleared"`
	Preview []previewEntryView `json:"preview,omitempty"`
	Message string             `json:"message,omitempty"`
}

func (s *Server) updateAssetFields(ctx context.Context, _ *sdk.CallToolRequest, in updateAssetFieldsIn) (
	*sdk.CallToolResult, updateAssetFieldsOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, updateAssetFieldsOut{}, err
	}
	if err = checkAssetIDs(in.AssetIDs); err != nil {
		return nil, updateAssetFieldsOut{}, err
	}
	if len(in.Fields) == 0 {
		return nil, updateAssetFieldsOut{}, errors.New("fields is required")
	}
	inputs, err := s.resolveFieldInputs(ctx, claims.WorkspaceID, in.Fields)
	if err != nil {
		return nil, updateAssetFieldsOut{}, err
	}

	if len(in.AssetIDs) > bulkPreviewThreshold && !in.Confirm {
		fieldIDs := make([]string, len(inputs))
		for i, f := range inputs {
			fieldIDs[i] = f.FieldID
		}
		entries, pErr := s.d.AssetFields.BulkPreview(ctx, claims.WorkspaceID, in.AssetIDs, fieldIDs)
		if pErr != nil {
			return nil, updateAssetFieldsOut{}, toolErr(pErr)
		}
		out := updateAssetFieldsOut{
			Message: "Nothing was written. Review the existing values that would be overwritten, then call " +
				"update_asset_fields again with confirm=true.",
		}
		for _, e := range entries {
			out.Preview = append(out.Preview, previewEntryView{
				FieldID: e.FieldID, FieldName: e.FieldName, AssetsWithValue: e.AssetsWithValue,
				DistinctValues: e.DistinctValues,
			})
		}
		return nil, out, nil
	}

	res, err := s.d.AssetFields.BulkSetValues(ctx, claims.WorkspaceID, claims.UserID, in.AssetIDs, inputs)
	if err != nil {
		return nil, updateAssetFieldsOut{}, toolErr(err)
	}
	// Keep full-text search in sync with the new text values (as the REST API does).
	go func(ids []string) {
		bg := context.WithoutCancel(ctx)
		for _, id := range ids {
			_ = s.d.Assets.RefreshFTS(bg, id)
		}
	}(append([]string(nil), in.AssetIDs...))
	return nil, updateAssetFieldsOut{Applied: true, Updated: res.Updated, Cleared: res.Cleared}, nil
}

func (s *Server) resolveFieldInputs(ctx context.Context, workspaceID string, in []fieldUpdateIn) (
	[]service.SetFieldValueInput, error,
) {
	var byKey map[string]string
	out := make([]service.SetFieldValueInput, 0, len(in))
	for _, f := range in {
		id, err := s.resolveFieldID(ctx, workspaceID, f, &byKey)
		if err != nil {
			return nil, err
		}
		out = append(out, service.SetFieldValueInput{FieldID: id, Value: f.Value})
	}
	return out, nil
}

// resolveFieldID returns the definition ID for f, loading the key index into
// byKey on first use.
func (s *Server) resolveFieldID(
	ctx context.Context, workspaceID string, f fieldUpdateIn, byKey *map[string]string,
) (string, error) {
	if f.FieldID != "" {
		return f.FieldID, nil
	}
	if f.FieldKey == "" {
		return "", errors.New("each field needs field_key or field_id")
	}
	if *byKey == nil {
		m, err := s.fieldIDsByKey(ctx, workspaceID)
		if err != nil {
			return "", err
		}
		*byKey = m
	}
	id, ok := (*byKey)[f.FieldKey]
	if !ok {
		return "", userErr("unknown field key %q (see damask://field-definitions)", f.FieldKey)
	}
	return id, nil
}

func (s *Server) fieldIDsByKey(ctx context.Context, workspaceID string) (map[string]string, error) {
	defs, err := s.d.Fields.List(ctx, workspaceID, "asset")
	if err != nil {
		return nil, toolErr(err)
	}
	byKey := make(map[string]string, len(defs))
	for _, d := range defs {
		byKey[d.Key] = d.ID
	}
	return byKey, nil
}

// ---- move_assets ----

type moveAssetsIn struct {
	AssetIDs  []string `json:"asset_ids"            jsonschema:"assets to move (max 500)"`
	ProjectID string   `json:"project_id,omitempty" jsonschema:"target project ID, or none to unassign; omit to keep the project"`
	FolderID  string   `json:"folder_id,omitempty"  jsonschema:"target folder ID, or root for no folder; omit to keep the folder"`
}

type moveFailure struct {
	AssetID string `json:"asset_id"`
	Error   string `json:"error"`
}

type moveAssetsOut struct {
	Moved          int           `json:"moved"            jsonschema:"assets whose move completed"`
	ProjectUpdated bool          `json:"project_updated"  jsonschema:"true once the project change was applied to every asset"`
	Failed         []moveFailure `json:"failed,omitempty" jsonschema:"assets whose folder move failed; the rest were still moved"`
}

func (s *Server) moveAssets(ctx context.Context, _ *sdk.CallToolRequest, in moveAssetsIn) (
	*sdk.CallToolResult, moveAssetsOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, moveAssetsOut{}, err
	}
	if err = checkAssetIDs(in.AssetIDs); err != nil {
		return nil, moveAssetsOut{}, err
	}
	if in.ProjectID == "" && in.FolderID == "" {
		return nil, moveAssetsOut{}, errors.New("project_id and/or folder_id is required")
	}
	ws := claims.WorkspaceID

	projectID, folderID, err := s.validateMove(ctx, ws, in)
	if err != nil {
		return nil, moveAssetsOut{}, err
	}

	// Everything is validated; from here on only service errors can fail a step.
	var out moveAssetsOut
	if in.ProjectID != "" {
		if err = s.d.Assets.BulkMoveProject(ctx, ws, in.AssetIDs, projectID); err != nil {
			return nil, out, toolErr(err)
		}
		out.ProjectUpdated = true
	}
	if in.FolderID == "" {
		out.Moved = len(in.AssetIDs)
		return nil, out, nil
	}
	for _, id := range in.AssetIDs {
		if _, mErr := s.d.Assets.Move(ctx, ws, id, service.MoveAssetParams{FolderID: folderID}); mErr != nil {
			out.Failed = append(out.Failed, moveFailure{AssetID: id, Error: errorMessage(mErr)})
			continue
		}
		out.Moved++
	}
	if len(out.Failed) > 0 {
		res := textResult(out)
		res.StructuredContent = out
		res.IsError = true
		return res, out, nil
	}
	return nil, out, nil
}

// validateMove resolves the move targets and checks every precondition so that
// nothing is modified when the request cannot be fully applied.
func (s *Server) validateMove(ctx context.Context, ws string, in moveAssetsIn) (
	projectID, folderID *string, err error,
) {
	if in.ProjectID != "" && in.ProjectID != projectNoneToken {
		if _, err = s.d.Projects.Get(ctx, ws, in.ProjectID); err != nil {
			return nil, nil, toolErr(err)
		}
		projectID = &in.ProjectID
	}
	if in.FolderID != "" && in.FolderID != folderRootToken {
		if folderID, err = s.validateMoveFolder(ctx, ws, in, projectID); err != nil {
			return nil, nil, err
		}
	}
	if err = s.checkAssetsExist(ctx, ws, in.AssetIDs); err != nil {
		return nil, nil, err
	}
	return projectID, folderID, nil
}

func (s *Server) validateMoveFolder(ctx context.Context, ws string, in moveAssetsIn, projectID *string) (
	*string, error,
) {
	f, err := s.d.Folders.Get(ctx, ws, in.FolderID)
	if err != nil {
		return nil, toolErr(err)
	}
	if projectID != nil && f.ProjectID != *projectID {
		return nil, errors.New("folder_id does not belong to project_id")
	}
	if in.ProjectID == "" {
		// Without a project change every asset must already be in the folder's project.
		if err = s.checkAssetsInProject(ctx, ws, in.AssetIDs, f.ProjectID); err != nil {
			return nil, err
		}
	}
	return &in.FolderID, nil
}

func (s *Server) checkAssetsExist(ctx context.Context, ws string, ids []string) error {
	unique := map[string]struct{}{}
	for _, id := range ids {
		unique[id] = struct{}{}
	}
	n, err := s.d.Assets.CountByIDs(ctx, ws, ids)
	if err != nil {
		return toolErr(err)
	}
	if int(n) != len(unique) {
		return errors.New("not found: one or more assets do not exist in this workspace; nothing was moved")
	}
	return nil
}

func (s *Server) checkAssetsInProject(ctx context.Context, ws string, ids []string, projectID string) error {
	for _, id := range ids {
		a, err := s.d.Assets.Get(ctx, ws, id)
		if err != nil {
			return toolErr(err)
		}
		if a.ProjectID == nil || *a.ProjectID != projectID {
			return userErr("asset %s is not in the folder's project; pass project_id as well. Nothing was moved", id)
		}
	}
	return nil
}

// ---- rename_asset ----

type renameAssetIn struct {
	AssetID string `json:"asset_id" jsonschema:"asset ID"`
	Name    string `json:"name"     jsonschema:"new file name (extension is preserved)"`
}

type renameAssetOut struct {
	Asset assetCompact `json:"asset"`
}

func (s *Server) renameAsset(ctx context.Context, _ *sdk.CallToolRequest, in renameAssetIn) (
	*sdk.CallToolResult, renameAssetOut, error,
) {
	claims, err := s.requireRole(ctx, auth.Editor)
	if err != nil {
		return nil, renameAssetOut{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, renameAssetOut{}, errors.New("name is required")
	}
	a, err := s.d.Assets.Rename(ctx, claims.WorkspaceID, in.AssetID, name)
	if err != nil {
		return nil, renameAssetOut{}, toolErr(err)
	}
	return nil, renameAssetOut{Asset: s.compact(a, nil)}, nil
}
