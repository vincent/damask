<p align="center">
  <h1>Damask</h1>
</p>
<p align="center">
  <img src="https://raw.githubusercontent.com/vincent/damask/refs/heads/main/cmd/server/web/static/damask.logo.webp" alt="Damask" width="200" />
</p>

<p align="center">
  <a href="https://opensource.org/licenses/Apache-2.0">
    <img src="https://img.shields.io/badge/License-Apache%202.0-blue.svg" alt="License: Apache 2.0" />
  </a>
</p>

<h2 align="center">Self-hosted Digital Asset Management</h2>

<p align="center">
  Single binary · local-first · multi-tenant
  <br />
  <a href="https://staging.damask.studio/login"><strong>Try the demo »</strong></a>
</p>

<br />

|                                                                                                                                                         |                                                                                                                                           |
| :-----------------------------------------------------------------------------------------------------------------------------------------------------: | :---------------------------------------------------------------------------------------------------------------------------------------: |
| ![Assets grid & folders](https://raw.githubusercontent.com/vincent/damask/refs/heads/main/cmd/server/web/static/docs/screenshot_asset_folders_drop.png) | ![Open asset](https://raw.githubusercontent.com/vincent/damask/refs/heads/main/cmd/server/web/static/docs/screenshot_asset_open.dark.png) |
|     ![Workflow editor](https://raw.githubusercontent.com/vincent/damask/refs/heads/main/cmd/server/web/static/docs/screenshot_workflows_editor.png)     |      ![Share](https://raw.githubusercontent.com/vincent/damask/refs/heads/main/cmd/server/web/static/docs/screenshot_share_new.png)       |

---

## Features

**Asset management**

- Upload, search, paginate, bulk tag, bulk move
- Projects and folders for organisation
- Tags with optional controlled vocabulary
- EXIF metadata extraction from photos (camera, exposure, GPS opt-in, date)
- Media tag extraction from audio/video (ID3, Vorbis, iTunes atoms, RIFF INFO)
- Custom metadata fields on assets and projects (text, number, date, boolean, select, URL)
- Asset versioning with non-destructive rollback and content-hash deduplication
- Collections: workspace-scoped named sets that cross project boundaries
- Visual similarity search: find visually similar images using perceptual hashing; backfill existing library from workspace settings
- Append-only activity log (renames, retags, moves, field changes, version restores, shares)

**Processing**

- ImageMagick for image thumbnails and transforms
- FFmpeg for video and audio transcoding
- PDF thumbnail generation
- OCR text extraction with full-text search
- Background removal via ImageRouter

**Variants**

- Multiple output variants per asset: resize, crop, format conversion, background removal, AI prompt
- Promote variant to main asset or set as thumbnail
- Variant thumbnails and rerun support
- Variant drafts: preview-and-pick before committing
- Shared variants: per-variant public links with visitor name gate and ZIP export
- Lightroom-style creation sidebar in the asset lightbox
- Bulk operations: apply one or more workflow on multiple assets

**Sharing**

- Password-protected share links
- Expiring share links
- Client review mode — public commenting without an account

**Ingress**

- Sources: IMAP, SFTP, WebDAV, S3-compatible, Email API
- Bundled SMTP server — email attachments ingested directly
- Rule engine per source (filename patterns, MIME types, metadata)
- Scheduled polling and manual trigger

**Integrations**

- OIDC login, Google OAuth, Canva OAuth
- Google Drive and Canva ingress sources
- ImageRouter AI model integration (workspace-scoped API key)

**Workflows**

- Visual trigger/action builder with async job execution

**Mobile**

- Responsive layout with bottom navigation, slide-in drawer, touch-friendly interactions

**Observability**

- OpenTelemetry tracing (plugs into any OTel-compatible backend)

## MCP server (AI agents)

Damask serves the [Model Context Protocol](https://modelcontextprotocol.io) at `POST /mcp` on the same origin as the API, so agents such as Claude Desktop, Claude Code or Cursor can search, organise, transform and publish your library. It runs inside the API process and calls the same services as the REST API, so every role check applies unchanged.

**Connect a client**

1. Create an API token in the app (or `POST /api/v1/api-tokens` with a session). The `dmk_…` secret is shown once.
2. Point your MCP client at the server using the Streamable HTTP transport and the token as a Bearer credential:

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

With Claude Code: `claude mcp add --transport http damask https://damask.example.com/mcp --header "Authorization: Bearer dmk_xxxx"`.

Only `Authorization: Bearer` is accepted on `/mcp` (a session JWT works too, but a `dmk_` token is recommended); the browser session cookie is ignored. The server is stateless: each request is a self-contained JSON-RPC call answered with JSON, so `GET /mcp` (SSE) is not offered.

**Read-only mode.** Create the token with the *viewer* role. Viewer tokens can search and read but every write tool is refused. An editor token can do everything an editor can in the UI; a token never exceeds its owner's workspace role.

**Tools.** `list_projects`, `search_assets`, `get_asset`, `tag_assets`, `update_asset_fields`, `move_assets`, `rename_asset`, `upload_asset`, `create_variant`, `generate_recipe`, `create_share`, `find_similar`, `run_workflow`, `get_run_status`, `publish`, `get_activity`. Catalogs (field definitions, recipes, variant capabilities, workflow node schemas, OCR languages) are MCP resources under `damask://…`. Errors are the same human-readable messages the REST API returns (e.g. `invalid_recipe: steps[0].op: unknown_op`).

**Not available over MCP:** any delete, workspace settings, members and invites, AI provider keys, API-token management, authentication, workflow authoring and ingress sources. Those stay in the UI. `upload_asset` accepts files up to 10 MB (base64).

**Controls**

- **Feature flag:** `mcp_enabled` (workspace setting, default on). Turn it off with `PUT /api/v1/workspace/settings` (owner only) and `/mcp` answers `403 mcp_disabled`. That endpoint replaces the whole settings object, so send the current `version_retention_count`, `exif_keep` and `exif_keep_gps` along with `"mcp_enabled": false`.
- **Rate limit:** 120 requests per minute per token; beyond that `/mcp` returns `429` with a `Retry-After` header.


## Stack

- **Backend:** Go + Fiber v3 + SQLite (CGO-free via modernc)
- **Frontend:** SvelteKit 5 (runes) + Tailwind CSS v4 + SPA mode
- **Auth:** HMAC-SHA256 JWTs stored as httpOnly cookies (7-day expiry)
- **Storage:** Local filesystem (`Storage` interface, swappable for S3)
- **Jobs:** In-process SQLite-backed job queue (thumbnails, variants, ingress)
- **Ingress:** IMAP, SFTP, WebDAV, S3, Email API sources with rule engine
- **Mail server:** Bundled SMTP server (port 2525) forward emails directly into asset ingress
- **Real-time:** SSE event stream for live thumbnail updates

> **Single-node only.** Designed to run as one reliable instance on a modest VPS or local machine; multi-node is on the roadmap.

## Getting Started with Docker (recommended)

```yaml
damask:
  container_name: damask
  image: ghcr.io/vincent/damask:latest
  hostname: damask
  restart: unless-stopped
  environment:
    APP_SECRET: change-me-to-a-long-random-secret
    JWT_SECRET: change-me-to-a-long-random-secret
    BASE_URL: https://your.own.damask.com
  expose:
    - 2525
  ports:
    - 80:8080 # web
    - 25:2525 # to enable email ingress
  volumes:
    - damask_data:/data
```

or

```sh
docker run --name damask -h damask \
           --restart unless-stopped \
           -e APP_SECRET=change-me-to-a-long-random-secret \
           -e JWT_SECRET=change-me-to-a-long-random-secret \
           -e BASE_URL=https://your.own.damask.com \
           --expose 2525 \
           -p 80:8080 -p 25:2525 \
           -v /srv/damask/data:/data \
           ghcr.io/vincent/damask:latest
```

## Getting Started with local install

### Prerequisites

- Go 1.22+
- Node.js 20+
- ImageMagick 6 (for image processing)
- `rsvg-convert` (optional, for SVG thumbnails, included in Docker via `librsvg2-bin`)
  - For existing SVGs, open the asset and choose **Actions → Regenerate Thumbnail**.
- FFmpeg (optional, for video/audio processing)
- LibreOffice (optional, for document processing)
- Tesseract (optional, for OCR text extraction — install language packs e.g. `tesseract-ocr-eng`)

### Setup

```bash
# 1. Clone and enter the repo
git clone https://github.com/vincent/damask && cd damask

# 2. Copy and configure env
cp .env.example .env
# Edit JWT_SECRET and APP_SECRET, both must be >= 32 chars

# 3. Start dev servers (Go API + SvelteKit)
make dev
```

API: http://localhost:8080  
Web: http://localhost:5173

### First run

1. Open http://localhost:5173 and register the first account; this creates your workspace.
2. Upload assets via drag-and-drop or the upload button.
3. Invite team members from the workspace settings.

See [DEVELOPERS.md](DEVELOPERS.md#environment-variables) for the full list of environment variables.

## Bundled mail server

Damask includes an SMTP server (default port `2525`) that accepts inbound email and routes attachments directly into asset ingress. This enables workflows like emailing photos or documents to a dedicated address and having them appear in your library automatically.

**Setup:**

1. Configure an **Email API** ingress source in the UI and note the generated ingest token.
2. Point your MX record (or mail relay) at the Damask host, port `2525`.
3. Expose port `2525` (or `25` via port mapping in Docker requires root/CAP_NET_BIND_SERVICE).
4. Emails sent to `<ingest-token>@your.domain.com` are processed and attachments ingested according to the source's rule set.

## Reverse proxy

Damask binds to a single port (default `8080`). Place it behind a reverse proxy for TLS and large upload support.

> Set the upload limit generously : assets can be large video/audio files.

### Caddy

```caddy
your.domain.com {
    request_body {
        max_size 1GB
    }
    reverse_proxy localhost:8080
}
```

### Nginx

```nginx
server {
    listen 443 ssl;
    server_name your.domain.com;

    client_max_body_size 1G;

    location / {
        proxy_pass         http://localhost:8080;
        proxy_http_version 1.1;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Real-IP         $remote_addr;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;

        # Required for SSE (/api/v1/events)
        proxy_buffering    off;
        proxy_cache        off;
        proxy_read_timeout 3600s;
    }
}
```

## Troubleshooting

### ImageMagick PDF/PS policies

Remove policies from `/etc/ImageMagick-6/policy.xml` to enable PDF thumbnail generation:

```shell
sed -i \
    -e '/disable ghostscript format types/,+6d' \
    -e '/name="width"/d' \
    -e '/name="height"/d' \
    -e '/domain="path"/d' \
    /etc/ImageMagick-6/policy.xml
```

### Dirty DB migration

If the DB is stuck in a dirty migration state:

```bash
sqlite3 damask.db "UPDATE schema_migrations SET version=<last_clean_version>, dirty=0;"
```

Then restart the server to reapply the migration.
