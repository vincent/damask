# Phase 3 — port tests off the memory repository

## Goal

Every DB-touching test runs on real SQLite. `internal/repository/memory` is deleted.

## Why

- `internal/repository/memory` is 24 hand-written files, ~4.3k LOC, none generated, kept in step with `repository/interfaces.go` by hand.
- It is used by 39 test files: `internal/service` 31, `internal/workflow` 4, `internal/jobs` 3, plus its own `workflows_test.go`. No service or API unit test opens SQLite.
- It stubs methods with constants, so tests pass over untested paths: `IsProjectCover` and `IsWorkspaceIcon` return `false`, `RefreshFTS` returns `nil` (`internal/repository/memory/assets.go`), `ListComments`, `ListCommentsByShare` and `ListCommentsByShareAndAsset` return `nil, nil`.
- It does not enforce foreign keys, unique constraints or SQLite's ordering, so passing tests can describe behavior production never has.
- `Seed(...)` injects state ~216 times in service, jobs and workflow tests.

## Steps

Order by dependency. Old tests stay until their package is fully ported.

1. `service/tags` — template PR from Phase 2.
2. `service/projects`, `folders`, `collections`.
3. `service/assets`, `versions`, `variants` (+ `variants_actions`, `variants_swap`), `stack`, `duplicates`, `watermark`, `embed_tokens`.
4. `internal/workflow` (4 files).
5. `internal/jobs` (3 files).
6. Remaining `internal/service` files (users, workspace, workflows, auto-tag, ingress, shares, and the zero-`Seed` files).
7. Final PR: delete `internal/repository/memory`.

### Conversion rules

| Before                                             | After                                                                    |
| -------------------------------------------------- | ------------------------------------------------------------------------ |
| `memory.NewRealTagRepo()`                          | `d := testdb.New(t)` + `reposqlc.NewTagRepo(d)`                          |
| `repo.Seed(repository.Asset{...})`                 | `fx.Asset(t, d, fx.AssetOpts{...})`                                      |
| `repo.Items()`, `repo.Find(id)` (fake state)       | `d.RQ` queries or the public read path of the service/repo               |
| `memory.New...Repo()` wired into a service         | `testdb.Stores(t)` or per-repo `reposqlc.New...` constructors            |
| Literal IDs like `"ws_1"` without a parent row     | `fx.Workspace(...)`; use the returned ID                                 |

- Tests relying on fake-only behavior (no FK enforcement, insertion-order listing, no unique constraints) now hit real constraints. Each failure is a finding: fix the test (missing parent row, explicit `ORDER BY` expectation) or fix the code if production would misbehave. Never weaken the schema or disable FKs.
- Tests asserting only fake behavior (e.g. `memory/workflows_test.go`) are deleted, counted in the PR description, and replaced by a real-DB test if the behavior exists in the SQL repository (e.g. `FindCoveringWorkflow` priority → `internal/repository/sqlc`).
- Each PR adds real tests for stubbed methods in its area: `IsProjectCover`/`IsWorkspaceIcon` (assets/projects), `RefreshFTS` and FTS ranking (assets search), `ListComments*` (assets/shares), FK cascades on workspace/project/asset delete.
- Assertions on call counts and error injection through wrapper repos (`inner.Seed(...)` pattern in projects, folders, assets tests): keep the wrapper only where it injects a failure the real DB cannot produce, and wrap the real repo.
- Do not rename DTOs, reorder tests or restructure service code in these PRs.

### Default test run

Ported tests join default `go test ./...` (no build tag). Keep the `integration` tag only for tests needing ffmpeg or network.

**Outcome (final PR):** the `integration` tag is dropped. None of the 43 tagged tests needs ffmpeg or the network (the `custom_ffmpeg` tests only validate command strings; the suite passes with `ffmpeg` off `PATH`; no test skips). `SetupTestApp` now starts from the `testdb` template database instead of running every migration per test, which halved `internal/api` (about 146 s to 68 s). Measured on one machine, median of three runs, no recorded Phase 0 baseline exists (`baseline.md` was never created):

| | before | after |
| --- | --- | --- |
| `go test ./internal/...` (no tag) | 40 s | 75 s (includes the 43 formerly tagged files) |
| `go test -tags=integration ./internal/api/... ./internal/jobs/` | 146 s + 19 s (api and jobs in parallel: about 165 s of CI) | folded into the line above |

`make test-integration` and `.github/workflows/integration-tests.yml` are removed; `ci.yml` runs everything with `go test ./...`.

### `mockservice` stays

`internal/testutil/mockservice` (18 files, ~2.4k LOC) is the service boundary for Fiber handler tests. Keep it. Optional follow-up outside this plan: generate it with `moq` or `uber-go/mock` from `internal/service/interfaces.go`.

## Per-package checklist

Numbers measured on `main`: files importing `repository/memory` and `.Seed(` lines in those files.

| Order | Scope                                                                                                  | Test files | Seed sites | Status |
| ----- | ------------------------------------------------------------------------------------------------------ | ---------- | ---------- | ------ |
| 1     | `service`: tags                                                                                        | 1          | 1          | [x] (Phase 2 template) |
| 2     | `service`: projects (9), folders (6), collections (2)                                                  | 3          | 17         | [x]    |
| 3     | `service`: assets (26), versions (12), variants (22), variants_actions (2), variants_swap (2), stack (9), duplicates (12), watermark (4), embed_tokens (4), embed_tokens_variants (1) | 10 | 94 | [x]    |
| 4     | `workflow`: executor, executor_continuation, nodes_http_request, trigger_depth                         | 4          | 11         | [x]    |
| 5     | `jobs`: continuation_internal, workflow_http_request_internal, media_tags                              | 3          | 5          | [x]    |
| 6     | `service`: users (14), users_avatar (5), auto_tag (5), workspace_imagerouter (1), ingress (1), shares_public (1) | 6 | 27 | [x]    |
| 6     | `service`: workspace (22)                                                                              | 1          | 22         | [x]    |
| 6     | `service`: workflows (39)                                                                              | 1          | 39         | [x]    |
| 6     | `service`, no `Seed`: api_tokens, audit_log, custom_fields, exif, recipe_ai, recipes_audit, recipes, shares, text_tracks_repo | 9 | 0 | [x]    |
| 7     | `repository/memory` deleted; its own test (`workflows_test.go`) replaced by `repository/sqlc/workflows_test.go` | 1          | 4          | [x]    |
| **Total** |                                                                                                    | **39**     | **220**    |        |

Service totals: 31 files, 200 sites. Workflow 4 / 11, jobs 3 / 5. Re-run `grep -rl 'repository/memory' --include='*_test.go' internal` before each PR and update this table in the same PR.

## Gate / Acceptance

- Per PR: package coverage >= baseline minus tolerance (Phase 0 floor); the three tracking numbers from the README are updated in the PR description.
- Final: `grep -r repository/memory .` returns nothing; `internal/repository/memory` no longer exists.
- Stubbed paths have real tests: `IsProjectCover`, `IsWorkspaceIcon`, `RefreshFTS`, `ListComments`, `ListCommentsByShare*`, FTS ranking, FK cascades.
- `go test ./...` wall time reported against the Phase 0 baseline.

## Risks & fallbacks

- **Slower unit tests.** Each test migrates a fresh DB. Use the template-database fallback from Phase 2; do not return to the fake.
- **Flaky ordering.** SQLite lists without `ORDER BY` in rowid or index order. Add `ORDER BY` in the query when production depends on it; otherwise sort in the assertion.
- **Large `Seed` blocks** (`workflows_test.go` 39, `assets_test.go` 26). Port in two PRs per file if the diff exceeds ~600 lines; keep old and new tests in separate files until the second PR.
- **Real bugs surfaced.** Fix in a separate commit inside the same PR with its own test, so the port diff stays reviewable.
- **Coverage dip from deleting fake code.** Judge by application coverage excluding test doubles.
- **Rollback.** Per-package PRs revert independently; `memory` stays until the final PR.

## PR checklist

- [ ] Only files in one package group touched (plus fixtures if needed).
- [ ] No `repository/memory` import left in the ported files.
- [ ] Failures from real constraints listed, each marked "test fixed" or "code fixed".
- [ ] Fake-only tests deleted: count stated.
- [ ] New real-path tests for stubbed methods listed.
- [ ] Per-package coverage before/after pasted; >= floor.
- [ ] Checklist table above updated.
- [ ] `go test ./...` and `make test-integration` green; `make lint` clean.
