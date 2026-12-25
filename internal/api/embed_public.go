package api

import (
	"errors"
	"mime"
	"strings"

	"damask/server/internal/service"

	"github.com/gofiber/fiber/v3"
)

const embedThumbRetryAfterSeconds = 5

// embedCSP is sent with every public embed response. Public files are
// uploaded by workspace members and served from the app origin, so a file a
// browser renders as a document (HTML, SVG, XML...) must never run script or
// reach the API with a visitor's session cookie. The sandbox gives the
// response an opaque origin; images and media still display.
const embedCSP = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'"

// embedInlineSafe reports whether a MIME type is passive media that browsers
// display without executing content: raster images, video and audio. Other
// types (SVG, HTML, PDF, anything unknown) are served as attachments;
// <img>/<video> embeds ignore Content-Disposition, so SVG logos still render.
func embedInlineSafe(mimeType string) bool {
	mt, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return false
	}
	switch {
	case strings.HasPrefix(mt, "video/"), strings.HasPrefix(mt, "audio/"):
		return true
	case strings.HasPrefix(mt, "image/"):
		return !strings.Contains(mt, "svg") && !strings.Contains(mt, "xml")
	}
	return false
}

// setEmbedSecurityHeaders forbids MIME sniffing and sandboxes the response.
func setEmbedSecurityHeaders(c fiber.Ctx) {
	c.Set("X-Content-Type-Options", "nosniff")
	c.Set("Content-Security-Policy", embedCSP)
}

// resolvePublicEmbed loads the token's current-version file metadata, mapping
// service.ErrGone to 410 (revoked) and anything else to 404 (unknown token).
// 410 must be distinguished from 404 here — ErrorStatusResponse has no Gone
// case, so a revoked token must never reach it.
func (s *Server) resolvePublicEmbed(c fiber.Ctx, tokenParam string) (*service.ResolvedEmbed, error) {
	resolved, err := s.embedTokens.ResolveCurrentFile(c.Context(), service.ExtractTokenID(tokenParam))
	if err != nil {
		if errors.Is(err, service.ErrGone) {
			return nil, fiber.NewError(fiber.StatusGone, "link_revoked")
		}
		return nil, fiber.NewError(fiber.StatusNotFound, "embed token not found")
	}
	return resolved, nil
}

// setEmbedCacheHeaders sets Cache-Control: public, no-cache and an ETag derived
// from the version content hash, then checks If-None-Match. Unlike
// setCacheHeaders (private, max-age), this directive lets CDNs cache the
// response but forces revalidation on every request — required so that an
// embed link always reflects whichever version is current.
// Returns true if the response is a 304 (caller must return nil without a body).
func setEmbedCacheHeaders(c fiber.Ctx, etag string) bool {
	c.Set("Cache-Control", "public, no-cache")
	c.Set("ETag", `"`+etag+`"`)
	if inm := c.Get("If-None-Match"); inm != "" && inm == `"`+etag+`"` {
		c.Status(fiber.StatusNotModified)
		return true
	}
	return false
}

// handlePublicEmbedFile streams the current-version file for a public embed token.
//
// @Summary Stream the current-version file for a public embed token
// @Description Unauthenticated. Always serves whatever version is current at request time. Returns Cache-Control: public, no-cache so CDNs revalidate on every request, but sets ETag from the version's content hash so a CDN can serve a 304 when the content hasn't changed. Raster images, video and audio are served inline; other types (SVG, HTML, PDF...) as attachments. Every response is sandboxed (CSP sandbox, nosniff).
// @Tags Public Embed
// @Param token path string true "16-char base62 embed token"
// @Success 200 {file} binary
// @Success 304 "Not Modified (ETag matched)"
// @Failure 404 {object} ErrorResponse "Token not found"
// @Failure 410 {object} ErrorResponse "Token revoked"
// @Router /e/{token} [get].
func (s *Server) handlePublicEmbedFile(c fiber.Ctx) error {
	resolved, err := s.resolvePublicEmbed(c, c.Params("token"))
	if err != nil {
		return err
	}

	return s.streamPublicEmbed(c, resolved)
}

// streamPublicEmbed applies embed cache and security headers and streams the
// resolved file: inline for passive media, as an attachment otherwise.
func (s *Server) streamPublicEmbed(c fiber.Ctx, resolved *service.ResolvedEmbed) error {
	if setEmbedCacheHeaders(c, resolved.ContentHash) {
		return nil
	}

	rc, err := s.storage.Get(c.Context(), resolved.StorageKey)
	if err != nil {
		return errRes(c, fiber.StatusInternalServerError, "could not read file")
	}

	contentType := resolved.MimeType
	if contentType == "" {
		contentType = contentTypeOctetStream
	}
	disposition := "attachment"
	if embedInlineSafe(contentType) {
		disposition = "inline"
	}
	setEmbedSecurityHeaders(c)
	c.Set("Content-Type", contentType)
	c.Set(
		"Content-Disposition",
		mime.FormatMediaType(disposition, map[string]string{apiFilenameKey: resolved.Filename}),
	)
	return c.SendStream(rc)
}

// handlePublicEmbedVariant streams a variant of the current version for a public embed token.
//
// @Summary Stream a variant rendition for a public embed token
// @Description Unauthenticated. key is the version-independent variant key from EmbedTokenResponse.variants (e.g. "image_resize-1a2b3c4d"): after a new version is uploaded and its variants rebuilt, the same URL serves the new rendition. Same cache semantics as GET /e/:token.
// @Tags Public Embed
// @Param token path string true "16-char base62 embed token (optionally slug-prefixed)"
// @Param key path string true "Variant key"
// @Success 200 {file} binary
// @Success 304 "Not Modified (ETag matched)"
// @Failure 404 {object} ErrorResponse "Token or variant not found"
// @Failure 410 {object} ErrorResponse "Token revoked"
// @Router /e/{token}/variants/{key} [get].
func (s *Server) handlePublicEmbedVariant(c fiber.Ctx) error {
	resolved, err := s.embedTokens.ResolveVariantFile(
		c.Context(), service.ExtractTokenID(c.Params("token")), c.Params("key"),
	)
	if err != nil {
		if errors.Is(err, service.ErrGone) {
			return fiber.NewError(fiber.StatusGone, "link_revoked")
		}
		return fiber.NewError(fiber.StatusNotFound, "embed variant not found")
	}
	return s.streamPublicEmbed(c, resolved)
}

// handlePublicEmbedThumb streams the current-version thumbnail for a public embed token.
//
// @Summary Stream the current-version thumbnail for a public embed token
// @Description Unauthenticated. Same token resolution and ETag semantics as GET /e/:token. Returns 202 with a Retry-After header when the thumbnail has not finished generating yet — this is a normal, expected state for recently uploaded assets, not an error.
// @Tags Public Embed
// @Param token path string true "16-char base62 embed token"
// @Success 200 {file} binary
// @Success 202 {object} map[string]interface{} "Thumbnail not ready yet"
// @Success 304 "Not Modified (ETag matched)"
// @Failure 404 {object} ErrorResponse "Token not found"
// @Failure 410 {object} ErrorResponse "Token revoked"
// @Router /e/{token}/thumb [get].
func (s *Server) handlePublicEmbedThumb(c fiber.Ctx) error {
	resolved, err := s.resolvePublicEmbed(c, c.Params("token"))
	if err != nil {
		return err
	}

	if resolved.ThumbnailKey == nil {
		c.Set("Retry-After", "5")
		return c.Status(fiber.StatusAccepted).JSON(fiber.Map{
			"status":      "pending",
			"retry_after": embedThumbRetryAfterSeconds,
		})
	}

	if setEmbedCacheHeaders(c, resolved.ContentHash) {
		return nil
	}

	rc, err := s.storage.Get(c.Context(), *resolved.ThumbnailKey)
	if err != nil {
		return errRes(c, fiber.StatusInternalServerError, "could not read thumbnail")
	}

	ct := resolved.ThumbnailContentType
	if ct == "" {
		ct = contentTypeImageJPEG
	}
	setEmbedSecurityHeaders(c)
	c.Set("Content-Type", ct)
	return c.SendStream(rc)
}
