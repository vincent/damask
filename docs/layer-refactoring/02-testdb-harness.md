# Phase 2 — one test database harness

## Goal

One way to get a test database, and SQL-level fixtures that replace the fake's `Seed`.

## Why

Three ways to get a test DB exist today:

1. `db.Open(":memory:")` in `internal/db/db.go`. Runs all migrations, unique in-memory name per call, WAL, `busy_timeout`, `_txlock=immediate`, split writer/reader pools. Used directly by two tests in `internal/repository/sqlc` (`assets_search_test.go`, `workflow_run_final_test.go`).
2. `internal/testhelpers.SetupTestApp`: the full app on real SQLite. Used by the 41 integration-tagged tests in `internal/api` (and the 2 in `internal/jobs`).
3. `sql.Open("sqlite", ":memory:?_foreign_keys=ON")` in `internal/queue/queue_test.go` and `queue_retry_test.go`, which runs `dbpkg.RunMigrations` on a single pool and bypasses the `db.Open` pragmas (WAL, `busy_timeout`) and split pools.

Meanwhile 39 test files (service 31, workflow 4, jobs 3, plus the fake's own test) use `internal/repository/memory` and inject state with `Seed(...)`, ~216 calls in service/jobs/workflow. A shared harness is the prerequisite for porting them.

`app.buildRepos` (`internal/app/repos.go`) is unexported, so tests outside `internal/app` cannot build the real repositories the same way production does.

## Steps

1. **Inventory `Seed` receivers.** Run `grep -rn '\.Seed(' internal --include='*_test.go'` and group by entity. Measured receivers: assets (`repo`, `assetRepo`, `assets`), users, workspaces (`wsRepo`, `workspaces`), workflows, versions, variants (`varRepo`), projects, folders, auto-tag suggestions (1), shares (1). Limit the fixture API to these entities; add others only when a port needs them.
2. **Export `app.NewStores(db *db.DB) Stores`.** Rename `buildRepos`/`repos` and export it; `Build` calls it. No behavior change; `internal/app` tests stay green. Phase 4 later adds `Stores.WithTx`.
3. **Create `internal/testdb`:**
   ```go
   // New returns a migrated in-memory database closed on test cleanup.
   func New(t testing.TB) *db.DB // db.Open(":memory:"), t.Cleanup(Close)

   // Stores returns the production repositories over a fresh test database.
   func Stores(t testing.TB) (*db.DB, app.Stores)
   ```
   Import direction: `testdb` imports `app` and `db`; `app` never imports `testdb`.
4. **Create fixtures** in `internal/testdb/fx`, inserting through the sqlc `Queries` (`db.WQ`), never through repositories under test:
   ```go
   ws  := fx.Workspace(t, d, fx.WorkspaceOpts{Name: "Acme"})
   p   := fx.Project(t, d, fx.ProjectOpts{WorkspaceID: ws.ID})
   a   := fx.Asset(t, d, fx.AssetOpts{WorkspaceID: ws.ID, ProjectID: &p.ID})
   ```
   Rules: every function returns the inserted row; options have defaults for every NOT NULL column; parents are created on demand (`fx.Asset` without `WorkspaceID` creates a workspace); IDs are generated unless given. Fixtures call `t.Helper()` and `t.Fatalf` on error.
5. **Migrate the existing direct users** (`internal/repository/sqlc` tests, `queue` tests) to `testdb.New`. `db.Open` already enforces `foreign_keys(1)` per connection, so FK behavior is preserved. `queue.New` takes `dbgen.Queries`; pass `d.WQ`.
6. **Template PR: port `internal/service/tags_test.go`.** It has two helpers and one `Seed` site (line ~145), so it is small. The PR sets the conversion idiom documented in Phase 3 and shows before/after run time.

## Gate / Acceptance

- `testdb.New(t)` and `testdb.Stores(t)` exist, documented in `DEVELOPERS.md` ("Writing tests").
- Ported `internal/service/tags_test.go` runs < 50 ms per test (check `go test -run . -v ./internal/service -count=1`) and the PR shows before/after timings and package coverage.
- No test opens a database any other way except `internal/db` tests of `Open` itself and the migration tests.
- `go test ./...` and `make test-integration` green; coverage per package >= baseline.

## Risks & fallbacks

- **Per-test migration cost.** `db.Open` runs 60 migrations per call. Measure first. If a test exceeds the 50 ms budget, build one migrated template database per package in `TestMain` and clone it (`VACUUM INTO` a file in `t.TempDir()` or `sqlite3_deserialize`-style copy). Do not weaken migrations or skip them.
- **Import cycle** `testdb -> app -> service -> (tests)`. Test files of `service` import `testdb` from `package service_test` or a `_test` package; internal-package tests (`package service`) cannot import `app` if `app` imports `service`. Fallback: `testdb.New` (no `app`) plus per-package constructors for the 1-2 repos a test needs, `reposqlc.NewTagRepo(d)`. `testdb.Stores` is only for external test packages.
- **Fixture sprawl.** Cap the API at the Seed inventory. Review new `fx.*` functions in PRs.
- **FK order failures.** Fixtures create parents; a failing insert is a fixture bug, not a reason to disable FKs.

## PR checklist

- [ ] `app.NewStores` exported; `Build` uses it.
- [ ] `internal/testdb` with `New`, `Stores`, `fx` for the inventoried entities.
- [ ] `Seed` inventory pasted in the PR description.
- [ ] `internal/service/tags_test.go` ported; before/after timings shown.
- [ ] `internal/repository/sqlc` and `internal/queue` tests use `testdb.New`.
- [ ] `DEVELOPERS.md` documents the harness.
- [ ] Coverage per package >= baseline.
