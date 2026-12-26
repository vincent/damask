package mcp

import (
	"fmt"
	"time"

	"damask/server/internal/assetio"
	"damask/server/internal/service"
)

// assetCompact is the slim record returned by search and write tools.
type assetCompact struct {
	ID               string   `json:"id"`
	OriginalFilename string   `json:"original_filename"`
	MimeType         string   `json:"mime_type"`
	Tags             []string `json:"tags"`
	Size             int64    `json:"size"`
	ThumbnailURL     *string  `json:"thumbnail_url,omitempty"`
}

type assetDetail struct {
	assetCompact

	ProjectID    *string   `json:"project_id,omitempty"`
	FolderID     *string   `json:"folder_id,omitempty"`
	Width        *int64    `json:"width,omitempty"`
	Height       *int64    `json:"height,omitempty"`
	VersionCount int64     `json:"version_count"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type fieldValueView struct {
	FieldID string `json:"field_id"`
	Key     string `json:"key"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Value   any    `json:"value"`
}

type variantView struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Status      string    `json:"status"`
	Title       string    `json:"title"`
	Size        *int64    `json:"size,omitempty"`
	DownloadURL string    `json:"download_url"`
	CreatedAt   time.Time `json:"created_at"`
}

// folderView is one folder; the tree is flattened in depth-first order and
// linked through parent_id (the SDK cannot derive schemas for recursive types).
type folderView struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	ParentID   *string `json:"parent_id,omitempty"`
	AssetCount int64   `json:"asset_count"`
}

type duplicateView struct {
	AssetID          string  `json:"asset_id"`
	VersionNum       int64   `json:"version_num"`
	OriginalFilename string  `json:"original_filename"`
	ProjectID        *string `json:"project_id,omitempty"`
	IsDeletedVersion bool    `json:"is_deleted_version"`
}

func (s *Server) thumbURL(a *service.AssetDTO) *string {
	if a.CurrentVersionID == nil || a.ThumbnailKey == nil {
		return nil
	}
	u := fmt.Sprintf("%s/api/v1/assets/%s/versions/%s/thumb", s.baseURL(), a.ID, *a.CurrentVersionID)
	return &u
}

func (s *Server) variantURL(assetID, variantID string) string {
	return fmt.Sprintf("%s/api/v1/assets/%s/variants/%s/file", s.baseURL(), assetID, variantID)
}

func (s *Server) compact(a *service.AssetDTO, tags []string) assetCompact {
	if tags == nil {
		tags = []string{}
	}
	return assetCompact{
		ID:               a.ID,
		OriginalFilename: a.OriginalFilename,
		MimeType:         a.MimeType,
		Tags:             tags,
		Size:             a.Size,
		ThumbnailURL:     s.thumbURL(a),
	}
}

func (s *Server) variantToView(assetID string, v *service.VariantDTO) variantView {
	return variantView{
		ID:          v.ID,
		Type:        v.Type,
		Status:      v.Status,
		Title:       v.Title,
		Size:        v.Size,
		DownloadURL: s.variantURL(assetID, v.ID),
		CreatedAt:   v.CreatedAt,
	}
}

func flattenFolders(tree []*service.FolderTreeDTO) []*folderView {
	out := []*folderView{}
	for _, f := range tree {
		out = append(out, &folderView{ID: f.ID, Name: f.Name, ParentID: f.ParentID, AssetCount: f.AssetCount})
		out = append(out, flattenFolders(f.Children)...)
	}
	return out
}

func duplicateToView(d *assetio.DuplicateMatch) *duplicateView {
	if d == nil {
		return nil
	}
	return &duplicateView{
		AssetID:          d.AssetID,
		VersionNum:       d.VersionNum,
		OriginalFilename: d.OriginalFilename,
		ProjectID:        d.ProjectID,
		IsDeletedVersion: d.IsDeletedVersion,
	}
}
