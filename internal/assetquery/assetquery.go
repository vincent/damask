// Package assetquery holds the asset-list query grammar shared by the REST
// handlers and the MCP tools: filter parsing, sort tokens and pagination cursors.
package assetquery

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"damask/server/internal/service"
)

const (
	// FolderRoot is the folder_id value meaning "assets without a folder".
	FolderRoot = "root"
	// DefaultLimit is the page size used when none (or an invalid one) is given.
	DefaultLimit = int64(50)
	// MaxLimit is the largest accepted page size.
	MaxLimit = int64(100)
	// MaxFieldFilters is the maximum number of custom field filters per query.
	MaxFieldFilters = 5

	// SortFieldSize sorts by asset size.
	SortFieldSize = "size"
	// SortFieldTakenAt sorts by the capture date.
	SortFieldTakenAt = "taken_at"
	// SortFieldID sorts by asset ID.
	SortFieldID = "id"
	// CreatedAtField is the default sort/cursor field.
	CreatedAtField = "created_at"

	cursorParts     = 3
	cursorTimeFmt   = "2006-01-02 15:04:05"
	defaultFieldOp  = "eq"
	sortCreatedAsc  = "created_at_asc"
	sortTakenAtDesc = "taken_at_desc"
)

// Input is the raw (string-typed) form of the list query parameters.
type Input struct {
	Q            string
	Tags         string // comma-separated
	FolderID     string
	ProjectID    string
	CollectionID string
	Mime         string
	Sort         string
	Cursor       string
}

// ClampLimit returns n when it is within 1..MaxLimit, otherwise DefaultLimit.
func ClampLimit(n int64) int64 {
	if n > 0 && n <= MaxLimit {
		return n
	}
	return DefaultLimit
}

// Build converts the raw input into service list parameters.
func Build(workspaceID string, in Input, limit int64) (service.ListAssetsParams, error) {
	lp := service.ListAssetsParams{WorkspaceID: workspaceID, Limit: limit, SearchQuery: in.Q}

	if in.Tags != "" {
		for t := range strings.SplitSeq(in.Tags, ",") {
			lp.TagNames = append(lp.TagNames, strings.TrimSpace(strings.ToLower(t)))
		}
	}

	folderID, projectID, isRoot, err := ParseFolderFilter(in.FolderID, in.ProjectID)
	if err != nil {
		return lp, err
	}
	lp.FolderID, lp.ProjectID, lp.FolderIsRoot = folderID, projectID, isRoot

	if in.CollectionID != "" {
		lp.CollectionID = &in.CollectionID
	}
	if in.Mime != "" {
		lp.MimePrefix = &in.Mime
	}

	lp.SortField, lp.SortDesc = ParseSort(in.Sort)

	if in.Cursor != "" {
		if cv, cvErr := DecodeCursor(in.Cursor); cvErr == nil {
			lp.CursorField, lp.CursorValue, lp.CursorID = cv.Field, cv.Value, cv.ID
		}
	}
	return lp, nil
}

// ParseSort maps a sort token to the service sort field and direction.
// Unknown tokens (and created_at_desc) mean newest first.
func ParseSort(token string) (field string, desc bool) {
	switch token {
	case "size_asc":
		return SortFieldSize, false
	case "size_desc":
		return SortFieldSize, true
	case "id_asc":
		return SortFieldID, false
	case "id_desc":
		return SortFieldID, true
	case sortCreatedAsc:
		return sortCreatedAsc, false
	case SortFieldTakenAt:
		return SortFieldTakenAt, false
	case sortTakenAtDesc:
		return SortFieldTakenAt, true
	default:
		return "", true
	}
}

// ParseFolderFilter interprets the folder_id/project_id pair.
func ParseFolderFilter(folderParam, projectParam string) (folderID, projectID *string, isRoot bool, err error) {
	switch folderParam {
	case "":
		if projectParam != "" {
			return nil, &projectParam, false, nil
		}
		return nil, nil, false, nil
	case FolderRoot:
		if projectParam == "" {
			return nil, nil, false, errors.New("project_id is required when using folder_id=root")
		}
		return nil, &projectParam, true, nil
	default:
		return &folderParam, nil, false, nil
	}
}

// CursorVal is the decoded form of a pagination cursor.
type CursorVal struct {
	Field string // CreatedAtField, "size", or "id"
	Value string // stringified sort-field value
	ID    string // asset UUID tiebreaker
}

// EncodeCursor serialises a cursor into its opaque string form.
func EncodeCursor(v CursorVal) string {
	return base64.StdEncoding.EncodeToString([]byte(v.Field + "|" + v.Value + "|" + v.ID))
}

// DecodeCursor parses an opaque cursor produced by EncodeCursor.
func DecodeCursor(cursor string) (CursorVal, error) {
	b, err := base64.StdEncoding.DecodeString(cursor)
	if err != nil {
		return CursorVal{}, err
	}
	parts := strings.SplitN(string(b), "|", cursorParts)
	if len(parts) != cursorParts {
		return CursorVal{}, errors.New("malformed cursor")
	}
	return CursorVal{Field: parts[0], Value: parts[1], ID: parts[2]}, nil
}

// NextCursor returns the cursor for the page after assets, or nil when the page
// is not full (no more results).
func NextCursor(assets []*service.AssetDTO, limit int64, sortField string) *string {
	if int64(len(assets)) != limit || len(assets) == 0 {
		return nil
	}
	last := assets[len(assets)-1]
	cv := CursorVal{ID: last.ID}
	switch sortField {
	case SortFieldSize:
		cv.Field = SortFieldSize
		cv.Value = strconv.FormatInt(last.Size, 10)
	case SortFieldID:
		cv.Field = SortFieldID
		cv.Value = last.ID
	default:
		cv.Field = CreatedAtField
		cv.Value = last.CreatedAt.UTC().Format(cursorTimeFmt)
	}
	encoded := EncodeCursor(cv)
	return &encoded
}

// ValidFieldOperator reports whether op is a supported field filter operator.
func ValidFieldOperator(op string) bool {
	switch op {
	case "eq", "lt", "lte", "gt", "gte", "contains", "starts_with":
		return true
	default:
		return false
	}
}

// BuildFieldFilters validates explicit field filters (empty operator = eq).
func BuildFieldFilters(in []service.FieldFilter) ([]service.FieldFilter, error) {
	if len(in) == 0 {
		return nil, errors.New("no valid field filters provided")
	}
	if len(in) > MaxFieldFilters {
		return nil, fmt.Errorf("maximum of %d field filters allowed", MaxFieldFilters)
	}
	out := make([]service.FieldFilter, 0, len(in))
	for _, f := range in {
		if f.Operator == "" {
			f.Operator = defaultFieldOp
		}
		if f.Key == "" || !ValidFieldOperator(f.Operator) {
			return nil, fmt.Errorf("invalid field filter %q (operator %q)", f.Key, f.Operator)
		}
		out = append(out, f)
	}
	return out, nil
}
