# Unified persistence verification

Run `3xnrwugr` tested CDN `dev_v2` against published Core
`v1.4.0-rc.3` (commit `c29dd4f`). The runtime binary's
`go version -m` reported rc.3 during native acceptance. No deployed service or participant
data was used. The current pin is `v1.4.0-rc.4` (commit `1b498e5`).
Its production source is identical to rc.3. The later release corrects two
PostgreSQL acceptance assertions and passes [Core integration CI](https://github.com/Zubrium/core/actions/runs/50906694816).
CDN `make test`, `make vet` and full-profile test/vet/build passed against rc.4.
Core's [verification](https://github.com/Zubrium/core/blob/v1.4.0-rc.4/docs/PERSISTENCE-VERIFICATION.md)
and [scenario ledger](https://github.com/Zubrium/core/blob/v1.4.0-rc.4/tests/PERSISTENCE-ACCEPTANCE.md)
include the detailed backend and performance results.

## Checks

| Check | Result |
| --- | --- |
| Core `python3 tests/run.py unit`, `lint`, `e2e` | PASS, 208 unit and 75 registered e2e entries; unconfigured external tests can skip |
| Core `go test ./...`, `go vet ./...`, `go build ./...` | PASS |
| Core unit race, privacy race, runtime matrix race | PASS, 208 unit entries, FS/MinIO privacy 2/2, backend combinations 6/6 |
| Core failure matrix | PASS, 18/18 across six combinations; database failure injected at transaction boundary |
| Core Atlas init/drift and offline transfer | PASS on three dialects, 6/6 directed copies and 6/6 interrupted copies |
| Core synthetic next Atlas revision | PASS, 3/3 with preserved data, restart and drift checks |
| CDN each of 20 `go.work` modules, `go test -overlay=<test-overlay> ./...`, `go vet -overlay=<test-overlay> ./...`, `go build ./...` | PASS, 60/60 commands |
| Main `go test/vet/build` with `full`, `router`, `devfixtures` tags | PASS, 9/9 commands |
| `make lint-core-boundary` | PASS |
| `sh tests/qa/run-core-module-test.sh {unit,lint,e2e,vet,build}` | PASS against the published module; external checks require explicit inputs |
| Admin typecheck, test, build and ESLint | PASS, 350/350 tests in 73 files; build output redirected to the run directory |
| `sh tests/qa/run-website-red.sh unit` and `contract` | PASS, including 4/4 focused UI tests |
| Tagged publication acceptance, `./internal/composition` | PASS, 2/2 on private PostgreSQL/MinIO |
| Tagged Content restart and legacy-selection acceptance, `./cmd/zubrium` | PASS, 2/2 on private PostgreSQL/MinIO |
| Tagged Website feature import and persistence boundary, `./cmd/zubrium` | PASS, WEB-012/018, 2/2; import uses a protocol mock |
| Native full-tag binary, SQLite/FS | PASS login, protected request, credential revocation, CSRF, restart, Content and logout |
| Native Forms failure injection, restart and replay | PASS, interrupted reservation recovered with attachment and identical submission after another restart |
| Playwright against that binary | PASS 4/4 focused views, Content, data model, site pages and submissions; no full browser workflow claim |
| `sh tests/qa/run-website-red.sh integration` without isolated executor inputs | BLOCKED at preflight, exit 1. No fallback to a live Docker context |

The real MinIO privacy probe exposed a public policy accepted by status-only
validation. Core now checks the policy document. CDN S3 protocol fixtures were
updated for policy reads and conditional multipart probes. Publication and
WEB-012 initially failed on stale fixtures, then passed after correction.

## GitHub Actions

Core rc.4 passed [Go](https://github.com/Zubrium/core/actions/runs/50906694825),
[Atlas](https://github.com/Zubrium/core/actions/runs/50906694955),
[integration](https://github.com/Zubrium/core/actions/runs/50906694816) and
[load smoke, 4/4](https://github.com/Zubrium/core/actions/runs/50906694957).
Real S3 was skipped. CDN commit `870a70d` passed
[CI](https://github.com/Zubrium/cdn/actions/runs/50908720155), including
`make vet`, `make test`, `make test-full`, fresh PostgreSQL coverage,
build profiles and the production image. The first CDN CI run failed because
the coverage preflight lacked current Core database variables. The workflow
now provisions and isolates all 33 required database names.

## Acceptance scope

| Scenario | Expected | Observed |
| --- | --- | --- |
| CDN-01 | Full profile initializes all capabilities | Partial, native full-tag build starts; isolated sandbox profile unverified |
| CDN-02 | Login, revocation, CSRF and restart enforce session policy | PASS on native SQLite/FS |
| CDN-03 | Loader upload and Content publication survive end to end | Partial, Content restart and publication delivery pass; full Loader-to-Content flow unverified |
| CDN-04 | Website prerender and Router activation succeed | Partial, durable publication retry passes; isolated prerender worker and Router E2E unverified |
| CDN-05 | Immutable Forms submission survives restart | PASS on native SQLite/FS |

CDN ledger 2/5 complete. Core DB-12 remains 0/3 for released predecessors.
The v1.3.1 baseline requires offline transfer. A synthetic next revision passed
3/3. MinIO is S3-compatible; AWS S3 was not tested. Full Compose/browser E2E
requires a run-scoped mTLS executor and digest-pinned worker images. SQL
statement counts and lock waits were not instrumented in the short performance
samples. The samples showed throughput regressions of 22.0% on PostgreSQL/FS
and 12.6% on SQLite/FS versus v1.3.1.

## Disposable resources and cleanup

[Resource inventory](20261221-unified-persistence-resources.txt) lists the
private root, database names, roles, buckets and paths. PostgreSQL used 59175,
MariaDB 59176, MinIO 59173/59174, CDN 59177/59178 and Vite 59179. The run used
native processes, not a Docker context or VM. After verifying process command
lines against the run root, the three owned database/object processes were
stopped, the exact MinIO disk image was detached, and all seven ports were
confirmed closed. The run root was removed after checking its run marker,
absence of mounts and absence of processes using its executables. Its absence
was verified. No other resource was removed.
