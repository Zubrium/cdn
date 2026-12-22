# Unified persistence verification — RC6

CDN source `be19d568eccb1af8ca600d57204422a95eb56ae1` pins Core
`v1.4.0-rc.6` at `1a8321b`. Subsequent Core commits change CI and
verification documentation only. Runs used disposable resources and did not
access production services or participant data.

| Check | Result | Evidence |
| --- | --- | --- |
| Core unit, lint, build and integration | PASS, 210 unit entries and 76 registered E2E entries; external tests can skip | [Go](https://github.com/Zubrium/core/actions/runs/50941045672), [integration and race](https://github.com/Zubrium/core/actions/runs/50941045812) |
| Core Atlas and load smoke | PASS | [Atlas](https://github.com/Zubrium/core/actions/runs/50941045813), [load](https://github.com/Zubrium/core/actions/runs/50941045809) |
| Published Core runtime matrix with race detector | PASS 6/6 | [CI](https://github.com/Zubrium/cdn/actions/runs/50946742839), [result](persistence-rc6-race-backends/core-matrix.txt), [manifest](persistence-rc6-race-backends/manifest.txt), [cleanup](persistence-rc6-race-backends/cleanup.txt) |
| Core directed transfers and interrupted transfers | Earlier candidate, PASS 6/6 each | [Core verification](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md) |
| Core failure matrix and synthetic next Atlas revision | Earlier candidate, PASS 18/18 and 3/3 | [Core acceptance](https://github.com/Zubrium/core/blob/main/tests/PERSISTENCE-ACCEPTANCE.md) |
| Native CDN PostgreSQL/SQLite/MariaDB × FS/MinIO | PASS 6/6 | [CI](https://github.com/Zubrium/cdn/actions/runs/50940534380), [results](persistence-rc6-backends/results.txt), [manifest](persistence-rc6-backends/manifest.txt), [cleanup](persistence-rc6-backends/cleanup.txt) |
| Full Compose and browser | PASS deployment 1/1, path-only routing 1/1, WEB-038 1/1, browser 34/34 across 32 IDs | [CI](https://github.com/Zubrium/cdn/actions/runs/50942993982), [status](persistence-rc6-browser/status.txt), [ledger](persistence-rc6-browser/browser-scenario-results.txt), [WEB-038](persistence-rc6-browser/web038-result.txt), [cleanup](persistence-rc6-browser/cleanup-verification.txt) |
| Provider-backed pages | PASS 2/2 pages and Lighthouse routes | [CI](https://github.com/Zubrium/cdn/actions/runs/50940533792), [scenario](persistence-rc6-provider/feature-provider-scenario.txt), [cleanup](persistence-rc6-provider/cleanup-verification.txt) |
| CDN modular CI | PASS | [CI](https://github.com/Zubrium/cdn/actions/runs/50942993973) |
| CDN Go modules | PASS 60/60 commands in 20 modules, full main 3/3 | `go test` and `go vet` with test overlay, `go build ./...`; full main with `-tags=full` |
| Admin | PASS 4/4, 350/350 tests in 73 files | `pnpm --filter @website-engine/admin typecheck`, `test`, `build --outDir <private-temp>`, `pnpm lint` |

The native runner executed `python3 tests/qa/run-persistence-backends.py`.
Each combination checked login, Content locales, Loader multipart commit/replay,
file reads, restart and logout. MariaDB performed 30 repeated reads per
combination. Compose ran `python3 tests/qa/run-compose-acceptance.py` with and
without `WEBSITE_QA_FULL_BROWSER=1`. The full-browser run skipped the separate
provider scenario, which passed in its own job. WEB-038 forced a lost
Coordinator acknowledgement, observed the startup row lock and readiness gate,
and verified the same ready build after two restarts. Cleanup was verified.

## Findings and limits

RC5 fixed a reproducible cache invalidation race during file reads. The
original MariaDB/FS 503 was consistent with that race, but its exact cause
was not independently proven. RC6 removed an extra PostgreSQL read after each
module write using `RETURNING`. [Profiling](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md)
shows 2.08–2.13 SQL reads per CAS workload operation after the change versus
4.07 before it. Mixed PostgreSQL throughput remained 11.3–14.4% below v1.3.1
in three 30-second samples. The cause remains unconfirmed. One SQLite baseline
sample had one error; the other two had zero.

Individual PostgreSQL comparisons reported module reads -10.0%, file reads
-10.4% and sessions +9.7%. Each operation had one 30-second sample and no
errors. [Operation results](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md)
include CPU and latency.

MinIO is an actual S3-compatible server. AWS S3 was not tested because no
explicit disposable bucket and credentials were configured. A synthetic next
Atlas revision passed on all three dialects. No subsequent released revision
exists in the tested history. [RC5 evidence](unified-persistence-rc5.md) is
retained for the cache fix and earlier measurements.
