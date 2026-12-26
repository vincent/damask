package api

import (
	"damask/server/internal/auth"
	"damask/server/internal/mcp"

	"github.com/gofiber/fiber/v3"
)

// mountMCP registers the Model Context Protocol endpoint. It sits behind the
// same Bearer authentication as /api/v1 (session JWT or dmk_ API token) but
// never accepts the session cookie.
func (s *Server) mountMCP(app *fiber.App, tokenMaker *auth.Maker) {
	srv := mcp.New(mcp.Deps{
		Config:           s.cfg,
		Storage:          s.storage,
		Queue:            s.queue,
		Assets:           s.assets,
		Projects:         s.projects,
		Folders:          s.folders,
		Collections:      s.collections,
		Tags:             s.tags,
		Fields:           s.fields,
		AssetFields:      s.assetFields,
		Versions:         s.versions,
		Variants:         s.variants,
		Upload:           s.upload,
		Shares:           s.shares,
		Recipes:          s.recipes,
		Workflows:        s.workflows,
		Publish:          s.publish,
		AuditLog:         s.auditLog,
		Workspace:        s.workspace,
		StorageSvc:       s.storageSvc,
		VisualSimilarity: s.visualSimilaritySvc,
	})
	app.All("/mcp", mcp.BearerOnly(), auth.RequireAuth(tokenMaker), srv.Handler())
}
