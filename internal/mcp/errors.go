package mcp

import (
	"errors"
	"fmt"
	"log/slog"

	"damask/server/internal/apperr"
	"damask/server/internal/service"
	"damask/server/internal/variantjob"
)

// errorMessage renders err the way the REST API would put it in an
// ErrorResponse body, so agents see the same human-readable codes.
func errorMessage(err error) string {
	var dup *service.DuplicateConflictError
	var ve *variantjob.Error
	switch {
	case errors.As(err, &dup):
		return fmt.Sprintf("duplicate_content: identical content already exists as asset %s (%s)",
			dup.Match.AssetID, dup.Match.OriginalFilename)
	case errors.Is(err, service.ErrStorageLimitReached):
		return "storage_limit_reached: the workspace storage limit has been reached"
	case errors.Is(err, service.ErrInvalidVariantType):
		return "invalid variant type"
	case errors.Is(err, service.ErrInvalidVariantReq),
		errors.Is(err, service.ErrRecipeAIUnavailable),
		errors.As(err, &ve),
		errors.Is(err, apperr.ErrNotFound),
		errors.Is(err, apperr.ErrForbidden),
		errors.Is(err, apperr.ErrConflict),
		errors.Is(err, apperr.ErrInvalidInput):
		return err.Error()
	default:
		slog.Error("mcp: unhandled service error", "error", err)
		return "internal error"
	}
}

// toolErr converts a service error into a tool error with the API's message.
func toolErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(errorMessage(err))
}

func userErr(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}
