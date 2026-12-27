# MCP for AI agents

Damask includes a [Model Context Protocol](https://modelcontextprotocol.io) (MCP) server, so AI agents such as Claude Desktop, Claude Code or Cursor can search, organise, transform and publish your asset library. It runs inside the Damask process at `/mcp`. There is nothing extra to install or deploy.

Agents call the same services as the web app and the REST API, so every permission check applies unchanged. An agent can never do more than the token it connects with.

## Connect an agent

1. Open **Settings → API tokens** and create a token. The secret starts with `dmk_` and is shown only once.
2. Add Damask to your MCP client using the Streamable HTTP transport, with the token as a Bearer credential.

```json
{
  "mcpServers": {
    "damask": {
      "type": "http",
      "url": "https://damask.example.com/mcp",
      "headers": { "Authorization": "Bearer dmk_xxxxxxxxxxxx" }
    }
  }
}
```

With Claude Code:

```bash
claude mcp add --transport http damask https://damask.example.com/mcp \
  --header "Authorization: Bearer dmk_xxxxxxxxxxxx"
```

Use the public address of your Damask instance. Only `Authorization: Bearer` is accepted on `/mcp`: a `dmk_` token is recommended, and a session token also works. The browser session cookie is ignored.

The server is stateless. Each request is a self-contained JSON-RPC call answered with JSON, so there is no SSE stream (`GET /mcp`) to keep open.

## Read-only access

Create the token with the **Viewer** role. A viewer token can search and read everything its owner can see, but every tool that changes data is refused. An **Editor** token can do what an editor can in the app. A token's role never exceeds the role of the user who created it.

## Tools

| Tool                  | What it does                                                                                   | Needs  |
| --------------------- | ---------------------------------------------------------------------------------------------- | ------ |
| `list_projects`       | Projects with their folder tree and asset counts. Call this first.                             | Viewer |
| `search_assets`       | Full-text, tag, MIME, folder, project, custom-field and sort filters. Returns compact records. | Viewer |
| `get_asset`           | One asset with tags, custom fields and variants, optionally with its thumbnail.                | Viewer |
| `tag_assets`          | Add or remove a tag on up to 500 assets.                                                       | Editor |
| `update_asset_fields` | Set or clear custom field values. Previews first when more than 10 assets are affected.        | Editor |
| `move_assets`         | Move assets to a project and/or folder.                                                        | Editor |
| `rename_asset`        | Rename an asset (the extension is kept).                                                       | Editor |
| `upload_asset`        | Upload a file (base64, max 10 MB) as a new asset or a new version. Reports duplicates.         | Editor |
| `create_variant`      | Create a variant from a type and parameters, a saved recipe name, or inline recipe JSON.       | Editor |
| `generate_recipe`     | Turn a plain-language description into a validated recipe (not saved).                         | Editor |
| `create_share`        | Create a public share link with optional password, expiry and download settings.               | Editor |
| `find_similar`        | Visually similar images.                                                                       | Viewer |
| `run_workflow`        | List workflows, or trigger one on one or more assets.                                          | Editor |
| `get_run_status`      | Poll a workflow run or a publish run.                                                          | Viewer |
| `publish`             | List publish targets, or run an existing one.                                                  | Editor |
| `get_activity`        | Recent workspace activity, to verify what an agent just did.                                   | Viewer |

Triggering a workflow on a single asset (or none) needs the **Owner** role, the same as in the app. Running it on several assets needs Editor.

`create_variant` waits up to 60 seconds for the job. If it is not finished it returns `pending` with the job ID, and the agent can check again with `get_asset`.

## Resources

Catalogs are exposed as MCP resources rather than tools:

- `damask://field-definitions`: custom field keys, types and options
- `damask://recipes`: built-in and saved recipes
- `damask://variant-capabilities`: output formats and video resolution presets
- `damask://workflow-node-schemas`: workflow node types and their configuration
- `damask://ocr-languages`: OCR language codes available on the server

## Errors

Tool errors are the same human-readable messages the REST API returns, for example `invalid_recipe: steps[0].op: unknown_op`. They are written so an agent can correct its input and retry.

## What agents cannot do

These stay in the web app on purpose:

- Deleting anything (assets, versions, variants, workflows, publish targets, tags)
- Workspace settings, members and invites, AI provider keys, telemetry and API-token management
- Sign-in and account endpoints
- Creating or editing workflows, publish targets and ingress sources

## Controls

- **Enable or disable.** Workspace owners can switch MCP off under **Settings → API tokens**. While it is off, `/mcp` answers `403 mcp_disabled` for that workspace. It is on by default.
- **Rate limit.** 120 requests per minute per token. Beyond that, `/mcp` returns `429 Too Many Requests` with a `Retry-After` header (in seconds).
- **Demo mode.** MCP is not available in demo instances.
