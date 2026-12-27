# Developer guide

Reference material for contributors. See also [CONTRIBUTING.md](CONTRIBUTING.md) and [CLAUDE.md](CLAUDE.md).

## Commands

| Command         | Description                            |
| --------------- | -------------------------------------- |
| `make dev`      | Start Go server + SvelteKit dev server |
| `make build`    | Compile Go binary to `bin/server`      |
| `make test`     | Run Go tests                           |
| `make lint`     | Run golangci-lint + ESLint             |
| `make generate` | Run sqlc code generation               |

## Environment variables

| Variable                               | Default                                  | Description                                                                          |
| -------------------------------------- | ---------------------------------------- | ------------------------------------------------------------------------------------ |
| `PORT`                                 | `8080`                                   | API server port                                                                      |
| `BASE_URL`                             | `http://localhost:5173`                  | Public URL for share links and email webhooks                                        |
| `JWT_SECRET`                           | -                                        | **Required.** HMAC key, >= 32 chars                                                  |
| `APP_SECRET`                           | -                                        | **Required.** AES-256-GCM key for ingress config encryption, >= 32 chars             |
| `APP_ENV`                              | `development`                            | `development` or `production` (controls secure cookies)                              |
| `DB_PATH`                              | `./damask.db`                            | SQLite database path                                                                 |
| `QUEUE_WORKERS`                        | `4`                                      | Job worker pool size (transcode capped at 2)                                         |
| `FRONTEND_PATH`                        | -                                        | Serve frontend from disk instead of the embedded build                               |
| `STORAGE`                              | `local`                                  | Storage backend: `local`, `sftp`, or `s3`                                            |
| `STORAGE_LOCAL_PATH`                   | `./storage`                              | Asset storage directory (local backend)                                              |
| `STORAGE_SFTP_HOST`                    | -                                        | SFTP host                                                                            |
| `STORAGE_SFTP_PORT`                    | `22`                                     | SFTP port                                                                            |
| `STORAGE_SFTP_USER`                    | -                                        | SFTP username                                                                        |
| `STORAGE_SFTP_AUTH_METHOD`             | `password`                               | `password` or `key`                                                                  |
| `STORAGE_SFTP_PASSWORD`                | -                                        | SFTP password (auth method: password)                                                |
| `STORAGE_SFTP_PRIVATE_KEY`             | -                                        | PEM private key (auth method: key)                                                   |
| `STORAGE_SFTP_BASE_PATH`               | `/`                                      | Base path on the SFTP server                                                         |
| `STORAGE_SFTP_INSECURE_HOST_KEY`       | `false`                                  | Skip host key verification (not recommended)                                         |
| `STORAGE_S3_BUCKET`                    | -                                        | S3 bucket name                                                                       |
| `STORAGE_S3_REGION`                    | -                                        | S3 region                                                                            |
| `STORAGE_S3_ACCESSKEY`                 | -                                        | S3 access key                                                                        |
| `STORAGE_S3_SECRETKEY`                 | -                                        | S3 secret key                                                                        |
| `STORAGE_S3_BASE_PATH`                 | `/`                                      | Key prefix within the bucket                                                         |
| `SMTP_HOST`                            | -                                        | Outbound SMTP relay host                                                             |
| `SMTP_PORT`                            | `587`                                    | Outbound SMTP port                                                                   |
| `SMTP_SENDER`                          | -                                        | From address for outbound email                                                      |
| `SMTP_USER`                            | -                                        | SMTP auth username                                                                   |
| `SMTP_PASS`                            | -                                        | SMTP auth password                                                                   |
| `MAIL_PORT`                            | `2525`                                   | Bundled inbound SMTP server port                                                     |
| `MAIL_HOST`                            | -                                        | Override hostname advertised by the inbound SMTP server                              |
| `FFMPEG_PATH`                          | -                                        | Absolute or resolvable path to `ffmpeg`; `ffprobe` is inferred from the same install |
| `FFMPEG_HW_ACCEL`                      | -                                        | Video decode hw accel hint. Supported: `videotoolbox`, `vaapi`, `qsv`, `cuda`        |
| `SCRATCH_PURGE_TIME`                   | `03:00`                                  | Daily time (HH:MM) to purge variant draft scratch storage                            |
| `ENABLE_SCHEDULER`                     | `true`                                   | Enable automatic ingress polling                                                     |
| `IMAGEROUTER_API_KEY`                  | -                                        | Global fallback ImageRouter API key                                                  |
| `IMAGEROUTER_DEFAULT_MODEL`            | `black-forest-labs/FLUX-2-klein-4b:free` | Default image generation model                                                       |
| `IMAGEROUTER_DEFAULT_BG_REMOVE_MODEL`  | `bria/remove-background:free`            | Default background removal model                                                     |
| `IMAGEROUTER_RETRY_PAID_ON_FREE_LIMIT` | `false`                                  | Retry with a paid model when free tier is exhausted                                  |
| `OIDC_ISSUER_URL`                      | -                                        | OIDC provider issuer URL                                                             |
| `OIDC_CLIENT_ID`                       | -                                        | OIDC client ID                                                                       |
| `OIDC_CLIENT_SECRET`                   | -                                        | OIDC client secret                                                                   |
| `OIDC_LABEL`                           | `Sign in with SSO`                       | Login button label                                                                   |
| `GOOGLE_CLIENT_ID`                     | -                                        | Google OAuth client ID                                                               |
| `GOOGLE_CLIENT_SECRET`                 | -                                        | Google OAuth client secret                                                           |
| `CANVA_CLIENT_ID`                      | -                                        | Canva OAuth client ID                                                                |
| `CANVA_CLIENT_SECRET`                  | -                                        | Canva OAuth client secret                                                            |
| `OTEL_ENABLED`                         | `false`                                  | Enable OpenTelemetry tracing                                                         |
| `OTEL_ENDPOINT`                        | `http://localhost:8082/api/otel/v1`      | OTel collector endpoint                                                              |
| `OTEL_TOKEN`                           | `dev-token`                              | Bearer token for the OTel endpoint                                                   |

**Demo mode**

| Variable                    | Default              | Description                                  |
| --------------------------- | -------------------- | -------------------------------------------- |
| `DEMO_MODE`                 | `false`              | Enable demo mode (auto-reset, public access) |
| `DEMO_RESET_INTERVAL_HOURS` | -                    | Hours between demo resets                    |
| `DEMO_USER_EMAIL`           | `demo@damask.studio` | Demo workspace owner email                   |
| `DEMO_WORKSPACE_NAME`       | `Demo Agency`        | Demo workspace display name                  |
| `DEMO_BANNER`               | `true`               | Show the demo banner in the UI               |
| `DEMO_SIGNUP_URL`           | `/signup`            | URL the demo banner links to for sign-up     |

## Code Generation

The project uses four code generators. Run all backend generators with:

```bash
make generate
```

Run i18n separately with:

```bash
make i18n
```

### Pipeline

| Tool          | Input                                                  | Output                                    | When to re-run                                          |
| ------------- | ------------------------------------------------------ | ----------------------------------------- | ------------------------------------------------------- |
| **sqlc**      | `internal/db/migrations/*.up.sql` + `internal/db/queries/*.sql` | `internal/db/gen/*.go`                    | After adding a migration or editing queries             |
| **swag**      | Go source Swagger annotations                          | `internal/docs/{docs,swagger.yaml}`       | After adding/changing API handler annotations           |
| **openapi**   | `internal/docs/swagger.json`                           | `cmd/server/web/src/lib/api/types.gen.ts` | Runs automatically after swag (part of `make generate`) |
| **paraglide** | `cmd/server/web/messages/*.json`                       | `cmd/server/web/src/lib/paraglide/`       | After editing translation files                         |

Never edit generated files directly — they are overwritten on the next `make generate` / `make i18n` run.

The migrations are the only hand-edited schema source; sqlc reads them directly. CI (`check-sqlc-gen`) pins sqlc to v1.30.0 and fails if `internal/db/gen` is stale, so install the same version locally: `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.30.0`.

## Writing tests

Tests that touch the database run against real SQLite through the same `db.Open` the server uses (all migrations, WAL, `busy_timeout`, `foreign_keys(1)`, split writer/reader pools). Do not open a database any other way, except in `internal/db` tests of `Open`/migrations themselves.

| Need                                   | Use                                                     |
| -------------------------------------- | ------------------------------------------------------- |
| A migrated database                    | `testdb.New(t)` (`internal/testdb`), closed on cleanup  |
| The production repositories            | `stores.New(t)` (`internal/testdb/stores`) returns `(*db.DB, app.Stores)` |
| Rows to work with                      | `fx.*` (`internal/testdb/fx`)                           |

```go
d, st := stores.New(t)
ws := fx.Workspace(t, d, fx.WorkspaceOpts{Name: "Acme"})
p  := fx.Project(t, d, fx.ProjectOpts{WorkspaceID: ws.ID})
a  := fx.Asset(t, d, fx.AssetOpts{WorkspaceID: ws.ID, ProjectID: &p.ID})
svc := service.NewTagService(st.Tag, audit.NopWriter{}, service.TagServiceDeps{Assets: st.Asset})
```

- `testdb.New` migrates a template database once per test binary (~0.5 s) and copies it for each call (~7 ms), so per-test cost stays small. Migrations are never skipped.
- `fx` functions insert through the sqlc `Queries` (`d.WQ`), never through the repository under test. Each returns the inserted row, defaults every NOT NULL column, creates missing parents (an `fx.Asset` without `WorkspaceID` creates a workspace), and generates IDs unless you pass one. Foreign keys are enforced, so seed the workspace/asset a hard-coded ID refers to. Add a fixture only when a test needs it.
- `stores` imports `internal/app`, so it only works from external test packages (`package foo_test`) and packages `internal/app` does not import. Tests inside a package `internal/app` depends on (for example `internal/queue`) use `testdb.New` and construct what they need directly, such as `queue.New(d.WQ, n)` or `reposqlc.NewTagRepo(d)`.
- Install a recording OpenTelemetry tracer provider *after* the database is opened; otelsql panics on some migration statements while a span is recording.

## Structure

```
damask/
├── cmd/server/         # Go entry point + embedded web assets
│   └── web/            # SvelteKit frontend
├── internal/
│   ├── api/            # Fiber handlers and route registration
│   ├── auth/           # JWT maker + middleware
│   ├── config/         # Env-based config
│   ├── db/             # SQLite open + migrations
│   ├── db/gen/         # sqlc-generated queries (do not edit)
│   ├── events/         # SSE broadcast hub
│   ├── ingress/        # Ingress sources, rules engine, scheduler
│   ├── jobs/           # Background job handlers
│   ├── queue/          # SQLite-backed job queue + worker pool
│   ├── services/       # Asset upload, SMTP server
│   ├── storage/        # Storage interface + LocalStorage
│   └── transform/      # Image/video/audio/PDF processing
└── Makefile
```
