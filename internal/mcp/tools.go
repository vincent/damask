package mcp

import (
	"encoding/json"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolNames lists every tool this server registers, in registration order.
var toolNames = []string{
	"list_projects", "search_assets", "get_asset", "tag_assets", "update_asset_fields", "move_assets",
	"rename_asset", "upload_asset", "create_variant", "generate_recipe", "create_share", "find_similar",
	"run_workflow", "get_run_status", "publish", "get_activity",
}

// ToolNames returns the names of the registered tools.
func ToolNames() []string { return append([]string(nil), toolNames...) }

func (s *Server) registerTools() {
	s.registerFindTools()
	s.registerTransformTools()
	s.registerAutomateTools()
}

func boolPtr(b bool) *bool { return &b }

// readOnly marks a tool as side-effect free.
func readOnly() *sdk.ToolAnnotations { return &sdk.ToolAnnotations{ReadOnlyHint: true} }

// writes marks a non-destructive mutating tool.
func writes() *sdk.ToolAnnotations {
	return &sdk.ToolAnnotations{DestructiveHint: boolPtr(false)}
}

// textResult builds a result carrying v as JSON text plus any extra content.
func textResult(v any, extra ...sdk.Content) *sdk.CallToolResult {
	b, _ := json.Marshal(v)
	content := append([]sdk.Content{&sdk.TextContent{Text: string(b)}}, extra...)
	return &sdk.CallToolResult{Content: content}
}
