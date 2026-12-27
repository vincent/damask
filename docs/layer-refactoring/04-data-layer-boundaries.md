# Phase 4 — data-layer boundaries

## Goal

One data access path, explicit and CI-enforced. `internal/repository/interfaces.go` is deleted.

## Why

- `internal/repository/interfaces.go` is 1,016 lines and 28 interfaces. After Phase 3 its only implementation is `internal/repository/sqlc` (24 files, ~6.8k LOC, ~600 control-flow lines of DTO mapping, batch loops and transaction code). Constructors return the interface (`NewTagRepo(d *db.DB) repository.TagRepository`), so every method is declared twice.
- `internal/app/repos.go` `buildRepos` wires ~25 of these repos.
- The boundary is not enforced. `internal/db/gen` is imported by non-test code in `jobs` (26 files), `api` (4), `ingress` (4), `queue` (2), `mailserver` (2), `server` (3), `export`, `oauth`, `service` (`export.go`), `visualsimilarity`.
- `database/sql` appears in 28 non-test files outside `internal/db` and `internal/repository`: `internal/admin/*` (8), `internal/jobs/*` (5), `internal/demo/*` (2), `cmd/server/main_*.go` (2), `internal/testhelpers`, `service/variants_actions.go`, `service/export.go`, `audit/writer.go`, `api/demo.go`, `api/assets_similarity.go`, `visualsimilarity/service.go`, `queue/queue.go`, `export/builder.go`, `mailserver/mailserver_session.go`, `ingress/worker.go`.
- Transactions use six per-repo `RunInTx` copies (`versions`, `tags`, `users`, `custom_fields`, `workflows`, `workspace`), each rebuilding its repo around a `*sql.Tx`. `(*db.DB).WithTx(*sql.Tx)` already exists in `internal/db/db.go` but is not the shared entry point.

## Steps

1. **Concrete constructors.** `reposqlc.New*Repo` return concrete exported structs (`*TagRepo`). Delete `internal/repository/interfaces.go`. Move the DTO types it contains (`repository.Asset`, `repository.Workspace`, ...) to `internal/repository/types.go` unchanged.
   - Services keep consumer-side interfaces sized to what they use (declared in the service file that uses them) only where a seam is needed, e.g. for handler mocks or failure injection. No interface without a second implementation or a test double that needs it.
   - Do this one repository per PR, starting with the repos that have the fewest consumers.
2. **One transaction idiom.**
   - Add `func (d *DB) InTx(ctx context.Context, fn func(tx *DB) error) error` to `internal/db/db.go`, built on the existing `WithTx`: begin on the writer, run `fn`, commit or roll back, return `fn`'s error.
   - Add `Stores.WithTx(ctx, fn func(tx Stores) error) error` in `internal/app`, constructing all repositories over `tx *DB`.
   - Replace the six `RunInTx` methods and their call sites (`service/ingester.go`, `versions.go`, `tags.go`, `users.go`, and others found by `grep -rn RunInTx internal`).
   - Services take a small `Transactor` interface (`WithTx`) rather than a repo each.
3. **depguard rules** in `.golangci.yaml` (`linters.settings.depguard.rules`), non-test files only:
   ```yaml
   "db-gen-boundary":
     files: ["!$test", "!**/internal/repository/**", "!**/internal/jobs/**", "!**/internal/ingress/**",
             "!**/internal/queue/**", "!**/internal/export/**", "!**/internal/demo/**", "!**/internal/admin/**",
             "!**/internal/db/**"]
     deny:
       - pkg: damask/server/internal/db/gen
         desc: Access the database through internal/repository.
   "database-sql-boundary":
     files: ["!$test", "!**/internal/db/**", "!**/internal/queue/**", "!**/internal/admin/**", "!**/internal/repository/**"]
     deny:
       - pkg: database/sql$
         desc: Use internal/db or internal/repository.
   ```
   Verify the glob form against the installed golangci-lint version with a deliberate violation before relying on it. `internal/app`, `internal/testhelpers`, `cmd/server` (wiring and tests) need an explicit exception with a reason in a comment.
4. **Resolve the leaks outside the allowed list.** For each, either add a sqlc query + repository method, or add a named exception with a one-line reason in `.golangci.yaml`:
   - `api/assets.go`, `api/router.go`, `api/assets_similarity.go`, `api/demo.go`
   - `service/export.go`, `service/variants_actions.go`
   - `audit/writer.go`, `visualsimilarity/service.go`, `mailserver/*`, `oauth`
5. **Accepted for now:** `jobs` and `ingress` use `internal/db/gen` directly (the workspace comes from the job row, so workspace scoping is already in the query input). Convert opportunistically when touching a file; no dedicated PR.
6. **No mocks at this layer.** Phase 3 tests run on the real database; do not generate mocks for repositories.

## Progress

Boundary-rule PRs (steps 3 and 4), one rule per PR:

- [x] `db-gen-boundary`: depguard rule on `internal/db/gen`. Leaks fixed: `api` (job status via `reposqlc.JobRepo`, asset lookup and response builders via `service.AssetDTO`). Named exceptions (reason in `.golangci.yaml`): `mailserver`, `oauth`, `visualsimilarity`, `service/export.go`, `cmd/server`, `api/router_test_server.go`, `testdb`.
- [x] `database-sql-boundary`: depguard rule on `database/sql`. `internal/db` re-exports `ErrNoRows` and `NullString` so code that only tests for no-rows no longer imports `database/sql` (`api/demo.go`, `mailserver`, four `jobs` files); `service/variants_actions.go` takes `*db.DB`. Named exceptions (reason in `.golangci.yaml`): `jobs`, `ingress`, `audit/writer.go`, `export`, `service/export.go`, `visualsimilarity`, `demo`, `cmd/server`, `testhelpers`, `testdb`. Moving those onto `*db.DB` means rewiring `jobs.Deps.SQLDB` and ~60 test call sites; left for when those packages are touched.

One transaction idiom (step 2): done.

- [x] `db.InTx` is the only transaction implementation; `RunInTx` and `RunRegistrationTx` are gone (count 0). Nested `InTx` on a tx-scoped `*db.DB` joins the outer transaction. `db.DB.W()`/`R()` return the open tx when tx-scoped, so repositories doing raw SQL must use them instead of `d.Writer`/`d.Reader` (the writer pool has one connection; a raw `d.Writer` call inside a tx deadlocks).
- [x] Deviation from the plan: the `Stores` data struct and the `Transactor` interface (`WithTx(ctx, fn func(tx Stores) error) error`) live in `internal/repository`, not `internal/app`, because `service` cannot import `app`. `app.Stores` embeds `repository.Stores` and implements `Transactor`. Services take a `repository.Transactor`. (Superseded by the concrete-constructor work below: `Stores` now lives in `reposqlc` and `Transactor` in `service`.)
- Not converted: `service/variants_actions.go` (three self-contained transactions, never run inside `WithTx`), `jobs/media_tags.go`, `demo/seeder.go`/`wipe.go`. They still use `BeginTx` directly.

Concrete constructors (step 1), one repository per PR:

- [x] Prerequisite: `repository` cannot hold concrete `reposqlc` types (import cycle), so `Stores` and `NewStores(*db.DB)` moved to `internal/repository/sqlc`, and `Transactor` to `internal/service` (`WithTx(ctx, fn func(tx reposqlc.Stores) error) error`). `app.Stores` embeds `reposqlc.Stores` and implements it. Converted repos are `*reposqlc.XRepo` fields; unconverted ones remain interface fields until their PR.
- [x] `WorkflowWebhookRepo`
- [x] `StorageStatsRepo`
- [x] `EmbedTokenRepo`
- [x] `AutoTagSuggestionRepo`
- [x] `OAuthRepo` (was `OAuthConnectionRepository`)
- [x] `ExportConfigRepo`
- [x] `ExportRunRepo`
- [x] `ProjectFieldRepo`
- [x] `APITokenRepo`
- [x] `AssetFieldRepo`
- [x] `AuditLogRepo`
- [x] `CollectionRepo`
- [x] `PublishRepo` (`service.PublishRepository` stays as a consumer-side seam: publish tests wrap it to inject races)
- [x] `RecipeRepo`
- [x] `TextTrackRepo`
- [x] `FieldRepo`
- [x] `FolderRepo`
- [x] `IngressRepo`
- [x] `TagRepo`
- [x] `ProjectRepo`
- [x] `ShareRepo`
- [x] `UserRepo`
- [x] `VariantRepo`
- [x] `WorkflowRepo`
- [x] `WorkflowRunRepo` (`workflow.RunStore` stays as a consumer-side seam: executor tests wrap it to inject persistence failures)
- [x] `WorkspaceRepo`
- [x] `VersionRepo`
- [x] `AssetRepo`
- [x] All repositories converted. `internal/repository/interfaces.go` is gone; its DTO types moved unchanged to `internal/repository/types.go`. Consumer-side interfaces remain only where a test needs a seam: `service.PublishRepository` and `workflow.RunStore`.

## Gate / Acceptance

- `internal/repository/interfaces.go` does not exist (done: DTOs live in `types.go`); `grep -rn 'repository\.[A-Z][A-Za-z]*Repository' internal` returns only consumer-side interface definitions or nothing.
- `make lint` passes with the depguard rules enabled; a deliberate import of `internal/db/gen` from `internal/service` fails lint (verified once, not committed).
- `RunInTx` count is 0; one `InTx` implementation in `internal/db`.
- Coverage per package >= Phase 0 floor; `go test ./...` and `make test-integration` green.

## Risks & fallbacks

- **Mock seams.** Handler tests use `mockservice`, which is unaffected. Service tests that stub a repo to inject errors need a consumer-side interface; add it when the first compile error appears, not up front.
- **Transaction semantics.** `_txlock=immediate` and the writer pool mean `InTx` must begin on the writer; reads inside `fn` must use the tx (`WQ`/`RQ` both wrap the tx in `WithTx`). Add a test that a read inside `fn` sees uncommitted writes and that rollback discards them.
- **Rule scope too strict.** If the depguard rule blocks a legitimate file, add an exception with a reason; do not widen the allow list silently.
- **Large diff.** The interface deletion touches every service. Convert repo by repo and keep a temporary alias interface only inside a single PR.
- **Rollback.** Per-repo PRs revert independently; depguard rules can be added last with `severity: warning` if the cleanup stalls.

## PR checklist

- [ ] One repository converted per PR (or one boundary rule).
- [ ] No behavior change; DTOs not renamed.
- [ ] `Stores.WithTx` and `db.InTx` covered by a rollback test (PR 2 only).
- [ ] Each remaining `internal/db/gen` / `database/sql` leak has a query or a documented exception.
- [ ] depguard rule added with a verified failing example.
- [ ] Coverage per package >= floor; `make lint` and tests green.
- [ ] `internal/repository/interfaces.go` deleted (final PR).
