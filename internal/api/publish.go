package api

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/service"

	"github.com/gofiber/fiber/v3"
)

const (
	defaultPublishRunsPageSize = 20
	maxPublishRunsPageSize     = 100
)

// PublishTargetRequest is the body of POST and PUT /api/v1/publish-targets.
// project_id and target_type are only read on create. On update,
// target_config may be omitted, and empty string values inside it keep the
// stored value (so secrets such as the WordPress application password need
// not be re-sent) as long as the site does not change.
type PublishTargetRequest struct {
	ProjectID string `json:"project_id,omitempty"`
	Label     string `json:"label"`
	// TargetType is "wordpress".
	TargetType string `json:"target_type,omitempty"`

	// TargetConfig for wordpress: {"site_url","username","application_password"}.
	TargetConfig json.RawMessage `json:"target_config,omitempty" swaggertype:"object"`

	// SelectionType is project, folder (recursive), collection or tag.
	SelectionType string `json:"selection_type"`
	// SelectionValue is the folder id, collection id or tag name.
	SelectionValue string `json:"selection_value,omitempty"`
	// Rendition is "original" or a variant key from GET /api/v1/publish-targets/renditions.
	Rendition string `json:"rendition"`
	// FieldMap maps title, alt_text, caption, description to asset field keys.
	FieldMap     map[string]string `json:"field_map"`
	DeleteRemote bool              `json:"delete_remote"`
	// ScheduleType is manual or after_quiet.
	ScheduleType string `json:"schedule_type"`
	QuietMinutes *int64 `json:"quiet_minutes,omitempty"`
	Enabled      bool   `json:"enabled"`
}

// Valid implements Validator; field-level rules live in the service so they
// apply to every caller.
func (r *PublishTargetRequest) Valid(_ context.Context) map[string]string { return nil }

func (r *PublishTargetRequest) params() service.PublishTargetParams {
	return service.PublishTargetParams{
		ProjectID:      r.ProjectID,
		Label:          r.Label,
		TargetType:     r.TargetType,
		TargetConfig:   r.TargetConfig,
		SelectionType:  r.SelectionType,
		SelectionValue: r.SelectionValue,
		Rendition:      r.Rendition,
		FieldMap:       r.FieldMap,
		DeleteRemote:   r.DeleteRemote,
		ScheduleType:   r.ScheduleType,
		QuietMinutes:   r.QuietMinutes,
		Enabled:        r.Enabled,
	}
}

// ValidatePublishConfigRequest is the body of POST /api/v1/publish-targets/validate.
type ValidatePublishConfigRequest struct {
	// TargetType is "wordpress".
	TargetType string `json:"target_type"`

	TargetConfig json.RawMessage `json:"target_config" swaggertype:"object"`
}

func (r *ValidatePublishConfigRequest) Valid(_ context.Context) map[string]string {
	p := map[string]string{}
	if r.TargetType == "" {
		p["target_type"] = validationRequired
	}
	if len(r.TargetConfig) == 0 {
		p["target_config"] = validationRequired
	}
	return p
}

// PublishTargetResponse describes a publish target. target holds only
// non-secret connector settings (e.g. site_url, username).
type PublishTargetResponse struct {
	ID             string            `json:"id"`
	ProjectID      string            `json:"project_id"`
	Label          string            `json:"label"`
	TargetType     string            `json:"target_type"`
	Target         map[string]string `json:"target"`
	SelectionType  string            `json:"selection_type"`
	SelectionValue *string           `json:"selection_value,omitempty"`
	Rendition      string            `json:"rendition"`
	FieldMap       map[string]string `json:"field_map"`
	DeleteRemote   bool              `json:"delete_remote"`
	ScheduleType   string            `json:"schedule_type"`
	QuietMinutes   *int64            `json:"quiet_minutes,omitempty"`
	Enabled        bool              `json:"enabled"`
	LastRunAt      *string           `json:"last_run_at,omitempty"`
	LastRunStatus  *string           `json:"last_run_status,omitempty"`
	LastError      *string           `json:"last_error,omitempty"`
	CreatedAt      string            `json:"created_at"`
	UpdatedAt      string            `json:"updated_at"`
}

// PublishRunResponse describes one publish run.
type PublishRunResponse struct {
	ID              string  `json:"id"`
	PublishTargetID string  `json:"publish_target_id"`
	TriggeredBy     *string `json:"triggered_by,omitempty"`
	Status          string  `json:"status"` // pending, running, done or failed
	ItemsTotal      int64   `json:"items_total"`
	ItemsCreated    int64   `json:"items_created"`
	ItemsUpdated    int64   `json:"items_updated"`
	ItemsSkipped    int64   `json:"items_skipped"`
	ItemsDeleted    int64   `json:"items_deleted"`
	ItemsFailed     int64   `json:"items_failed"`
	Error           *string `json:"error,omitempty"`
	StartedAt       *string `json:"started_at,omitempty"`
	CompletedAt     *string `json:"completed_at,omitempty"`
	CreatedAt       string  `json:"created_at"`
}

// PublishItemResponse is an asset as published on the remote.
type PublishItemResponse struct {
	AssetID   string `json:"asset_id"`
	RemoteID  string `json:"remote_id"`
	RemoteURL string `json:"remote_url"`
	SyncedAt  string `json:"synced_at"`
}

// PublishRenditionResponse is a rendition that can be published.
type PublishRenditionResponse struct {
	Key   string  `json:"key"`
	Type  string  `json:"type"`
	Title *string `json:"title,omitempty"`
	Count int     `json:"count"`
}

func publishTargetToResponse(d *service.PublishTargetDTO) PublishTargetResponse {
	return PublishTargetResponse{
		ID:             d.ID,
		ProjectID:      d.ProjectID,
		Label:          d.Label,
		TargetType:     d.TargetType,
		Target:         d.Target,
		SelectionType:  d.SelectionType,
		SelectionValue: d.SelectionValue,
		Rendition:      d.Rendition,
		FieldMap:       d.FieldMap,
		DeleteRemote:   d.DeleteRemote,
		ScheduleType:   d.ScheduleType,
		QuietMinutes:   d.QuietMinutes,
		Enabled:        d.Enabled,
		LastRunAt:      formatOptTime(d.LastRunAt),
		LastRunStatus:  d.LastRunStatus,
		LastError:      d.LastError,
		CreatedAt:      d.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt:      d.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func publishRunToResponse(d *service.PublishRunDTO) PublishRunResponse {
	return PublishRunResponse{
		ID:              d.ID,
		PublishTargetID: d.PublishTargetID,
		TriggeredBy:     d.TriggeredBy,
		Status:          d.Status,
		ItemsTotal:      d.Counts.Total,
		ItemsCreated:    d.Counts.Created,
		ItemsUpdated:    d.Counts.Updated,
		ItemsSkipped:    d.Counts.Skipped,
		ItemsDeleted:    d.Counts.Deleted,
		ItemsFailed:     d.Counts.Failed,
		Error:           d.Error,
		StartedAt:       formatOptTime(d.StartedAt),
		CompletedAt:     formatOptTime(d.CompletedAt),
		CreatedAt:       d.CreatedAt.UTC().Format(time.RFC3339),
	}
}

// handleListPublishTargets lists the workspace's publish targets.
//
// @Summary List publish targets
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Success 200 {array} PublishTargetResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Router /api/v1/publish-targets [get].
func (s *Server) handleListPublishTargets(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	ts, err := s.publish.List(c.Context(), claims.WorkspaceID)
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := make([]PublishTargetResponse, 0, len(ts))
	for _, t := range ts {
		out = append(out, publishTargetToResponse(t))
	}
	return c.JSON(out)
}

// handleCreatePublishTarget creates a publish target.
//
// @Summary Create a publish target
// @Description Configures pushing a project's assets into a CMS media library. target_type "wordpress" uses the core REST API with an Application Password (no plugin needed). Credentials are encrypted at rest and never returned. Owner only.
// @Tags Publish
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body PublishTargetRequest true "Target"
// @Success 201 {object} PublishTargetResponse
// @Failure 401 {object} ErrorResponse "Not authenticated"
// @Failure 403 {object} ErrorResponse "Not an owner"
// @Failure 404 {object} ErrorResponse "Project not found"
// @Failure 422 {object} ErrorResponse "Validation failed"
// @Router /api/v1/publish-targets [post].
func (s *Server) handleCreatePublishTarget(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	req, ok := decodeAndValidate(c, &PublishTargetRequest{})
	if !ok {
		return nil
	}
	dto, err := s.publish.Create(c.Context(), claims.WorkspaceID, claims.UserID, req.params())
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.Status(fiber.StatusCreated).JSON(publishTargetToResponse(dto))
}

// handleGetPublishTarget returns one publish target.
//
// @Summary Get a publish target
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Success 200 {object} PublishTargetResponse
// @Failure 404 {object} ErrorResponse "Not found"
// @Router /api/v1/publish-targets/{id} [get].
func (s *Server) handleGetPublishTarget(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	dto, err := s.publish.Get(c.Context(), claims.WorkspaceID, c.Params("id"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(publishTargetToResponse(dto))
}

// handleUpdatePublishTarget replaces a publish target's settings.
//
// @Summary Update a publish target
// @Description Full update. target_config is optional; empty values inside it keep the stored ones, unless the site changes: then every value (including the password) must be re-entered, and the change is refused once the target has published anything. Owner only, session only.
// @Tags Publish
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Param body body PublishTargetRequest true "Target"
// @Success 200 {object} PublishTargetResponse
// @Failure 403 {object} ErrorResponse "Not an owner"
// @Failure 404 {object} ErrorResponse "Not found"
// @Failure 409 {object} ErrorResponse "Site change on a target that has already published"
// @Failure 422 {object} ErrorResponse "Validation failed"
// @Router /api/v1/publish-targets/{id} [put].
func (s *Server) handleUpdatePublishTarget(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	req, ok := decodeAndValidate(c, &PublishTargetRequest{})
	if !ok {
		return nil
	}
	dto, err := s.publish.Update(c.Context(), claims.WorkspaceID, c.Params("id"), req.params())
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(publishTargetToResponse(dto))
}

// handleDeletePublishTarget deletes a publish target.
//
// @Summary Delete a publish target
// @Description Removes the target, its run history and asset mapping. Media already published remotely is not deleted. Owner only.
// @Tags Publish
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Success 204
// @Failure 403 {object} ErrorResponse "Not an owner"
// @Failure 404 {object} ErrorResponse "Not found"
// @Router /api/v1/publish-targets/{id} [delete].
func (s *Server) handleDeletePublishTarget(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	if err := s.publish.Delete(c.Context(), claims.WorkspaceID, c.Params("id")); err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.SendStatus(fiber.StatusNoContent)
}

// handleValidatePublishConfig tests unsaved connector settings.
//
// @Summary Test publish target settings
// @Description Connects to the remote with the given settings and checks the credentials can upload media. Owner only.
// @Tags Publish
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param body body ValidatePublishConfigRequest true "Settings"
// @Success 200 {object} map[string]bool
// @Failure 403 {object} ErrorResponse "Not an owner"
// @Failure 422 {object} ErrorResponse "Invalid settings or remote rejected them"
// @Router /api/v1/publish-targets/validate [post].
func (s *Server) handleValidatePublishConfig(c fiber.Ctx) error {
	req, ok := decodeAndValidate(c, &ValidatePublishConfigRequest{})
	if !ok {
		return nil
	}
	if err := s.publish.ValidateConfig(c.Context(), req.TargetType, req.TargetConfig); err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(fiber.Map{"ok": true})
}

// handleValidatePublishTarget tests a saved target's connection.
//
// @Summary Test a saved publish target
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Success 200 {object} map[string]bool
// @Failure 404 {object} ErrorResponse "Not found"
// @Failure 422 {object} ErrorResponse "Remote rejected the settings"
// @Router /api/v1/publish-targets/{id}/validate [post].
func (s *Server) handleValidatePublishTarget(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	if err := s.publish.Validate(c.Context(), claims.WorkspaceID, c.Params("id")); err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.JSON(fiber.Map{"ok": true})
}

// handleTriggerPublishRun starts a publish run.
//
// @Summary Run a publish target now
// @Description Enqueues a run that creates, updates or deletes remote media to match the selection. Editor or above.
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Success 202 {object} PublishRunResponse
// @Failure 404 {object} ErrorResponse "Not found"
// @Failure 409 {object} ErrorResponse "A run is already pending or running"
// @Router /api/v1/publish-targets/{id}/run [post].
func (s *Server) handleTriggerPublishRun(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	run, err := s.publish.Trigger(c.Context(), claims.WorkspaceID, claims.UserID, c.Params("id"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	return c.Status(fiber.StatusAccepted).JSON(publishRunToResponse(run))
}

// handleListPublishRuns lists a target's runs, newest first.
//
// @Summary List publish runs
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Param limit query int false "Page size (max 100)"
// @Param offset query int false "Offset"
// @Success 200 {array} PublishRunResponse
// @Failure 404 {object} ErrorResponse "Not found"
// @Router /api/v1/publish-targets/{id}/runs [get].
func (s *Server) handleListPublishRuns(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	limit, offset := defaultPublishRunsPageSize, 0
	if v, err := strconv.Atoi(c.Query("limit")); err == nil && v > 0 {
		limit = min(v, maxPublishRunsPageSize)
	}
	if v, err := strconv.Atoi(c.Query("offset")); err == nil && v > 0 {
		offset = v
	}
	runs, err := s.publish.ListRuns(c.Context(), claims.WorkspaceID, c.Params("id"), limit, offset)
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := make([]PublishRunResponse, 0, len(runs))
	for _, r := range runs {
		out = append(out, publishRunToResponse(r))
	}
	return c.JSON(out)
}

// handleGetPublishRun returns one run.
//
// @Summary Get a publish run
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Param runID path string true "Run ID"
// @Success 200 {object} PublishRunResponse
// @Failure 404 {object} ErrorResponse "Not found"
// @Router /api/v1/publish-targets/{id}/runs/{runID} [get].
func (s *Server) handleGetPublishRun(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	run, err := s.publish.GetRun(c.Context(), claims.WorkspaceID, c.Params("runID"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	if run.PublishTargetID != c.Params("id") {
		return errRes(c, fiber.StatusNotFound, "publish run not found")
	}
	return c.JSON(publishRunToResponse(run))
}

// handleListPublishItems lists what a target has published.
//
// @Summary List published items
// @Description Maps Damask asset ids to remote media ids and URLs.
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param id path string true "Target ID"
// @Success 200 {array} PublishItemResponse
// @Failure 404 {object} ErrorResponse "Not found"
// @Router /api/v1/publish-targets/{id}/items [get].
func (s *Server) handleListPublishItems(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	items, err := s.publish.ListItems(c.Context(), claims.WorkspaceID, c.Params("id"))
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := make([]PublishItemResponse, 0, len(items))
	for _, it := range items {
		out = append(out, PublishItemResponse{
			AssetID:   it.AssetID,
			RemoteID:  it.RemoteID,
			RemoteURL: it.RemoteURL,
			SyncedAt:  it.SyncedAt.UTC().Format(time.RFC3339),
		})
	}
	return c.JSON(out)
}

// handleListPublishRenditions lists renditions available in a project.
//
// @Summary List publishable renditions of a project
// @Description Returns "original" plus every variant definition (by stable variant key) present on the project's current versions, with how many assets have it.
// @Tags Publish
// @Produce json
// @Security BearerAuth
// @Param project_id query string true "Project ID"
// @Success 200 {array} PublishRenditionResponse
// @Failure 404 {object} ErrorResponse "Project not found"
// @Failure 422 {object} ErrorResponse "project_id missing"
// @Router /api/v1/publish-targets/renditions [get].
func (s *Server) handleListPublishRenditions(c fiber.Ctx) error {
	claims := auth.GetClaims(c)
	projectID := c.Query("project_id")
	if projectID == "" {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			apiErrorKey: "validation failed",
			"fields":    map[string]string{"project_id": validationRequired},
		})
	}
	rs, err := s.publish.ListRenditions(c.Context(), claims.WorkspaceID, projectID)
	if err != nil {
		return ErrorStatusResponse(c, err)
	}
	out := make([]PublishRenditionResponse, 0, len(rs))
	for _, r := range rs {
		out = append(out, PublishRenditionResponse{Key: r.Key, Type: r.Type, Title: r.Title, Count: r.Count})
	}
	return c.JSON(out)
}
