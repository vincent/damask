# Data-layer refactoring plan

Part of [DEVELOPERS.md](../../DEVELOPERS.md) reference material. Documentation only: nothing here changes code until a phase PR lands.

## Purpose

Three hand-maintained parallel copies of the same truth drift apart: the in-memory fake repository (`internal/repository/memory`) versus the real SQLite repositories, `internal/db/schema.sql` versus `internal/db/migrations`, and the 28-interface facade in `internal/repository/interfaces.go` versus the code behind it. This plan collapses each copy into the real thing, without losing test coverage. Every phase removes a duplicate and replaces it with a check that keeps the remaining source honest.

## What stays

- Single binary, SQLite via `modernc.org/sqlite`, golang-migrate migrations.
- sqlc as the query layer (`internal/db/gen`).
- Split writer/reader pools and the `_txlock=immediate` setup in `internal/db/db.go`.
- Lean SvelteKit frontend in `cmd/server/web` (not touched).
- Single composition root: `internal/app/app.go` `Deps`/`Build` builds one instance of each service shared by HTTP and job entry points (see `internal/app/convergence_test.go`).
- Integration tests in CI (`.github/workflows/integration-tests.yml`).
- `internal/service/interfaces.go` (29 interfaces) and `internal/testutil/mockservice` (18 files, ~2.4k LOC). This is the service boundary for Fiber handler tests and a legitimate mock seam. Not targeted.

## Principles

- Incremental. One PR per package; `main` stays shippable after every PR.
- Old tests stay until the package they cover is fully ported.
- Coverage is measured per package against the Phase 0 baseline.
- "Improved" means real tests for the paths the fake stubbed (`IsProjectCover`, `IsWorkspaceIcon`, `RefreshFTS`, `ListComments`, `ListCommentsByShare*`, FTS ranking, FK cascades), not a higher percentage alone.
- Behavior changes in production code are bugs found by the port, fixed in the same PR with a test.

## Phases

| Phase | Doc                                                                  | Effort | Behavior change                   | Gate                                                    |
| ----- | -------------------------------------------------------------------- | ------ | --------------------------------- | ------------------------------------------------------- |
| 0     | [Baseline & guardrails](#phase-0--baseline--guardrails) (this file)  | 0.5 d  | None                              | Baseline recorded, CI coverage floor green              |
| 1     | [01-schema-single-source.md](01-schema-single-source.md)             | 1-2 d  | `gen` gains `Workspaces.IsDemo`   | `internal/db/gen` delta fully explained; CI diff check  |
| 2     | [02-testdb-harness.md](02-testdb-harness.md)                         | 2 d    | None (adds `internal/testdb`)     | Ported `tags_test.go` runs < 50 ms                      |
| 3     | [03-port-tests-off-memory-repo.md](03-port-tests-off-memory-repo.md) | 2-3 wk | None expected; findings fixed     | Per-package coverage >= baseline; `memory` package gone |
| 4     | [04-data-layer-boundaries.md](04-data-layer-boundaries.md)           | 1-2 wk | None                              | `repository/interfaces.go` deleted; depguard green      |

Order is fixed: 2 needs 1 (fixtures use `Queries` for every column), 3 needs 2, 4 needs 3 (no fake left to satisfy the interfaces).

## Coverage accounting

- Baseline: run `make coverage` on `main` before Phase 1. Record per-package numbers (`go tool cover -func=coverage/merged.out`) in `docs/layer-refactoring/baseline.md` (created by the Phase 0 PR).
- CI floor: per-package minimum equal to baseline minus a small tolerance, set per package in the Phase 0 PR. A phase PR may not lower a floor without a note in the PR description.
- Three tracking numbers, updated in every Phase 3 PR:
  1. Share of DB-touching tests running on real SQLite. Start: 0 of 39 fake-using test files.
  2. Fake-only tests deleted (tests asserting behavior of the fake itself, e.g. `internal/repository/memory/workflows_test.go`).
  3. New real-path tests for previously stubbed methods.
- Line coverage dips when the fake's own test and code are removed. Report application coverage excluding test doubles (`internal/repository/memory`, `internal/testutil/mockservice`) so the number compares like with like.

## Phase 0 — baseline & guardrails

1. Run `make coverage`; record per-package coverage in `baseline.md`.
2. Record wall time for `go test ./...` and `make test-integration` (three runs each, median).
3. Add a CI step that fails when a package drops below its floor.
4. Decide later, with the Phase 3 numbers, whether to drop the `integration` build tag. Until then ported tests run in default `go test ./...`; the tag stays for ffmpeg and network tests.

No production code changes.

## What we deliberately don't do

- A big-bang service rewrite. Services keep their signatures.
- Switching the HTTP framework (Fiber v3) in the same pass.
- Renaming DTOs while porting tests. A test diff must show only setup and assertion changes.
- Keeping the memory repository around "just in case". It is deleted in the last Phase 3 PR.

## Corrected from review

- `internal/testutil/mockservice` is ~2.4k LOC across 18 files, not ~6.3k.
- Per-repo `RunInTx` exists in 6 repositories (`versions`, `tags`, `users`, `custom_fields`, `workflows`, `workspace` under `internal/repository/sqlc`), not 28; the 28 is the interface count in `repository/interfaces.go`.
- 43 files carry the `integration` tag: 41 in `internal/api`, 2 in `internal/jobs` (`event_log_retention_test.go`, `variant_draft_test.go`).
- `Seed(` appears 220 times in test files of service/jobs/workflow plus the fake's own test; 216 are in service/jobs/workflow (200 / 5 / 11). The 3 `seeder.Seed` calls in `internal/demo` are unrelated.
- `internal/db/db.go` already has `(*DB).WithTx(*sql.Tx)`; Phase 4 builds on it.
