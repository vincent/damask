package mcp

import (
	"context"
	"encoding/json"

	"damask/server/internal/transform"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const jsonMIME = "application/json"

type resourceDef struct {
	uri, name, desc string
	read            func(ctx context.Context, workspaceID string) (any, error)
}

func (s *Server) resourceDefs() []resourceDef {
	return []resourceDef{
		{
			"damask://field-definitions",
			"Field definitions",
			"Custom field definitions for assets and projects (key, type, options). Use keys with search_assets and update_asset_fields.",
			func(ctx context.Context, ws string) (any, error) {
				out := map[string]any{}
				for _, scope := range []string{"asset", "project"} {
					defs, err := s.d.Fields.List(ctx, ws, scope)
					if err != nil {
						return nil, err
					}
					views := make([]map[string]any, len(defs))
					for i, d := range defs {
						views[i] = map[string]any{
							"id": d.ID, "key": d.Key, "name": d.Name, "field_type": d.FieldType,
							"options": d.Options, "required": d.Required,
						}
					}
					out[scope] = views
				}
				return out, nil
			},
		},
		{
			"damask://recipes", "Recipes",
			"Built-in and saved recipes. Use a recipe's name as create_variant.recipe_name.",
			func(ctx context.Context, ws string) (any, error) { return s.d.Recipes.List(ctx, ws, "") },
		},
		{
			"damask://variant-capabilities", "Variant capabilities",
			"Output formats, formats accepted per variant type, and video resolution presets.",
			func(context.Context, string) (any, error) {
				return map[string]any{
					"formats":           transform.OutputFormats(),
					"variant_formats":   transform.VariantFormatIDs(),
					"video_resolutions": transform.VideoResolutionPresets(),
				}, nil
			},
		},
		{
			"damask://workflow-node-schemas", "Workflow node schemas",
			"Workflow node types with their ports and config schemas (read-only; workflows are authored in the UI).",
			func(context.Context, string) (any, error) { return s.d.Workflows.NodeSchemas(), nil },
		},
		{
			"damask://ocr-languages", "OCR languages",
			"Tesseract language codes available for OCR workflow nodes.",
			func(ctx context.Context, _ string) (any, error) {
				codes, err := transform.ListOCRLanguages(ctx)
				return map[string]any{"available": err == nil, "languages": codes}, nil
			},
		},
	}
}

func (s *Server) registerResources() {
	for _, def := range s.resourceDefs() {
		s.sdk.AddResource(&sdk.Resource{
			URI: def.uri, Name: def.name, Description: def.desc, MIMEType: jsonMIME,
		}, func(ctx context.Context, req *sdk.ReadResourceRequest) (*sdk.ReadResourceResult, error) {
			claims, err := principal(ctx)
			if err != nil {
				return nil, err
			}
			v, err := def.read(ctx, claims.WorkspaceID)
			if err != nil {
				return nil, toolErr(err)
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			return &sdk.ReadResourceResult{Contents: []*sdk.ResourceContents{
				{URI: req.Params.URI, MIMEType: jsonMIME, Text: string(b)},
			}}, nil
		})
	}
}
