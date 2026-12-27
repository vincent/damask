// Package mcp exposes the asset library to AI agents over the Model Context
// Protocol. It runs inside the API process, is mounted behind the same Bearer
// authentication as /api/v1, and calls the service layer directly.
package mcp

import (
	"context"
	"net/http"
	"strings"
	"time"

	"damask/server/internal/auth"
	"damask/server/internal/config"
	"damask/server/internal/queue"
	"damask/server/internal/service"
	"damask/server/internal/storage"
	"damask/server/internal/variantjob"
	"damask/server/internal/visualsimilarity"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	serverName        = "damask"
	serverVersion     = "1.0.0"
	maxRequestBytes   = 16 << 20
	defaultRatePerMin = 120
	sessionTimeout    = time.Minute
)

// Deps are the services the MCP tools call.
type Deps struct {
	Config           *config.Config
	Storage          storage.Storage
	Queue            queue.JobQueue
	Assets           service.AssetService
	Projects         service.ProjectService
	Folders          service.FolderService
	Collections      service.CollectionService
	Tags             service.TagService
	Fields           service.FieldService
	AssetFields      service.AssetFieldService
	Versions         service.VersionService
	Variants         service.VariantService
	Upload           service.UploadService
	Shares           service.ShareService
	Recipes          service.RecipeService
	Workflows        service.WorkflowService
	Publish          service.PublishService
	AuditLog         service.AuditLogService
	Workspace        service.WorkspaceService
	StorageSvc       service.StorageService
	VisualSimilarity *visualsimilarity.Service

	// JobStatus reports a background job's status and error message. Optional;
	// without it create_variant cannot detect failed jobs before its timeout.
	JobStatus func(ctx context.Context, workspaceID, jobID string) (status, errMsg string, err error)

	// RatePerMinute is the per-token request budget; 0 means the default (120).
	RatePerMinute int
	// Now overrides the clock for the rate limiter (tests).
	Now func() time.Time
}

// Server is the MCP endpoint: an SDK server plus the HTTP plumbing around it.
type Server struct {
	d       Deps
	sdk     *sdk.Server
	limiter *rateLimiter
	http    http.Handler
}

type principalKey struct{}

// New builds the MCP server with all tools and resources registered.
func New(d Deps) *Server {
	rate := d.RatePerMinute
	if rate <= 0 {
		rate = defaultRatePerMin
	}
	s := &Server{d: d, limiter: newRateLimiter(rate, time.Minute, d.Now)}
	s.sdk = sdk.NewServer(&sdk.Implementation{Name: serverName, Version: serverVersion}, &sdk.ServerOptions{
		Instructions: instructions,
	})
	s.registerTools()
	s.registerResources()

	// Stateless + JSON responses: every request is authenticated on its own and
	// carries its own principal, and nothing is pushed from the server.
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return s.sdk }, &sdk.StreamableHTTPOptions{
		Stateless:           true,
		JSONResponse:        true,
		MaxRequestBodyBytes: maxRequestBytes,
	})
	s.http = bridgePrincipal(h)
	return s
}

// Handler returns the Fiber handler for /mcp. It must run after auth.RequireAuth.
func (s *Server) Handler() fiber.Handler {
	adapted := adaptor.HTTPHandlerWithContext(s.http)
	return func(c fiber.Ctx) error {
		claims := auth.GetClaims(c)
		if claims == nil {
			return jsonError(c, fiber.StatusUnauthorized, "not authenticated")
		}
		if claims.IsDemo {
			return jsonError(c, fiber.StatusForbidden, "mcp_disabled: MCP is not available in demo mode")
		}

		if ok, retry := s.limiter.allow(limiterKey(claims)); !ok {
			c.Set(fiber.HeaderRetryAfter, itoa(retry))
			return jsonError(
				c,
				fiber.StatusTooManyRequests,
				"rate_limited: too many MCP requests; retry after "+itoa(retry)+"s",
			)
		}

		ws, err := s.d.Workspace.Get(c.Context(), claims.WorkspaceID)
		if err != nil {
			return jsonError(c, fiber.StatusInternalServerError, "could not load workspace")
		}
		if ws == nil || !ws.MCPEnabled {
			return jsonError(c, fiber.StatusForbidden,
				"mcp_disabled: MCP access is disabled for this workspace; a workspace owner can enable it in settings")
		}

		c.SetContext(context.WithValue(c.Context(), principalKey{}, claims))
		return adapted(c)
	}
}

// bridgePrincipal copies the authenticated claims from Fiber's user context
// into the net/http request context the SDK hands to tool handlers.
func bridgePrincipal(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fc, ok := adaptor.LocalContextFromHTTPRequest(r)
		if !ok {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		claims, _ := fc.Value(principalKey{}).(*auth.Claims)
		if claims == nil {
			http.Error(w, "unauthenticated", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), principalKey{}, claims)
		ctx = auth.WithActor(ctx, auth.Actor{Type: "user", UserID: &claims.UserID, WorkspaceID: &claims.WorkspaceID})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func limiterKey(c *auth.Claims) string {
	if c.APITokenID != "" {
		return "token:" + c.APITokenID
	}
	return "user:" + c.UserID
}

func jsonError(c fiber.Ctx, status int, msg string) error {
	return c.Status(status).JSON(fiber.Map{"error": msg})
}

// baseURL is the externally visible origin, without a trailing slash.
func (s *Server) baseURL() string {
	if s.d.Config == nil || s.d.Config.BaseURL == nil {
		return ""
	}
	return strings.TrimRight(s.d.Config.BaseURL.String(), "/")
}

func (s *Server) variantCreator() *variantjob.Creator {
	c := &variantjob.Creator{
		Assets:    s.d.Assets,
		Versions:  s.d.Versions,
		Variants:  s.d.Variants,
		Workspace: s.d.Workspace,
		Queue:     s.d.Queue,
	}
	if s.d.Config != nil {
		c.DefaultImageModel = s.d.Config.ImageRouter.DefaultModel
		c.DefaultBgRemoveModel = s.d.Config.ImageRouter.DefaultBgRemoveModel
	}
	return c
}

const instructions = `Damask asset library. Start with list_projects to learn project and folder IDs, ` +
	`then search_assets / get_asset. Read the damask:// resources for field definitions, recipes, ` +
	`variant capabilities, workflow node schemas and OCR languages. Errors are returned verbatim from ` +
	`the Damask API (e.g. "invalid_recipe: steps[0].op: unknown_op") — fix the input and retry. ` +
	`Destructive operations (deleting assets, versions, variants, workflows, targets) are intentionally unavailable.`

// BearerOnly rejects requests that do not carry an Authorization: Bearer
// header. /mcp never accepts the browser session cookie.
func BearerOnly() fiber.Handler {
	return func(c fiber.Ctx) error {
		if !strings.HasPrefix(c.Get(fiber.HeaderAuthorization), "Bearer ") {
			return jsonError(c, fiber.StatusUnauthorized, "missing Authorization: Bearer token")
		}
		return c.Next()
	}
}
