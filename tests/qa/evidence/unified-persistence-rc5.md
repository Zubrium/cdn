# Unified persistence verification — RC5

CDN source `daba5af6b2b1494860d7f1d67bdbd4167bec0a9a` pins Core
`v1.4.0-rc.5` at `a718adc`. Subsequent Core commits change only verification documentation, raw
measurements and the test-only profiling harness. All runs used disposable
resources. No production service or participant data was accessed.

| Check | Result | Evidence |
| --- | --- | --- |
| Core Go, Atlas, integration, load | PASS | [Go](https://github.com/Zubrium/core/actions/runs/50934730155), [Atlas](https://github.com/Zubrium/core/actions/runs/50934730200), [integration](https://github.com/Zubrium/core/actions/runs/50934730305), [load](https://github.com/Zubrium/core/actions/runs/50934730344) |
| Core runtime, directed transfers, interrupted transfers | PASS 6/6 each | [Core verification](https://github.com/Zubrium/core/blob/7921423/docs/PERSISTENCE-VERIFICATION.md) |
| Core failure matrix and synthetic next Atlas revision | PASS 18/18 and 3/3 | [Core acceptance](https://github.com/Zubrium/core/blob/v1.4.0-rc.5/tests/PERSISTENCE-ACCEPTANCE.md) |
| Real PostgreSQL outage/reconnect | PASS normal and race | [Core CI](https://github.com/Zubrium/core/actions/runs/50922680990) |
| Native CDN PostgreSQL/SQLite/MariaDB × FS/MinIO | PASS 6/6 | [CI](https://github.com/Zubrium/cdn/actions/runs/50936165715), [results](persistence-rc5-backends/results.txt), [manifest](persistence-rc5-backends/manifest.txt), [cleanup](persistence-rc5-backends/cleanup.txt) |
| Full Compose and browser | PASS deployment 1/1, path-only routing 1/1, browser 34/34 across 32 IDs | [CI](https://github.com/Zubrium/cdn/actions/runs/50936165697), [status](persistence-rc5-browser/status.txt), [ledger](persistence-rc5-browser/browser-scenario-results.txt), [cleanup](persistence-rc5-browser/cleanup-verification.txt) |
| Provider-backed pages | PASS 2/2 pages and Lighthouse routes | [CI](https://github.com/Zubrium/cdn/actions/runs/50936201986), [scenario](persistence-rc5-provider/feature-provider-scenario.txt), [cleanup](persistence-rc5-provider/cleanup-verification.txt) |
| CDN modular build and tests | PASS | [CI](https://github.com/Zubrium/cdn/actions/runs/50936165734) |
| Repeated performance comparison | PASS execution 12/12 samples, zero errors | [Core report](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md#release-candidate-5-verification) |

The native matrix ran `python3 tests/qa/run-persistence-backends.py` in a
GitHub-hosted job. Each combination checked login, Content locales, Loader
multipart commit/replay, file reads, restart and logout. MariaDB performed 30
repeated reads per combination. The manifest lists the exact run-owned
resources and cleanup verified their removal. The Compose jobs ran
`python3 tests/qa/run-compose-acceptance.py` with and without
`WEBSITE_QA_FULL_BROWSER=1`. The full-browser job did not run the separate
provider scenario, which passed in the provider job.

CDN `main` passed `go test ./...`, `go vet ./...`, `go build ./...` and
all three with `-tags=full` locally. A fresh sweep from each of the 20 workspace modules passed 60/60
`go test -overlay=<temporary> ./...`, `go vet -overlay=<temporary> ./...`
and `go build ./...` commands. Admin typecheck, test, build and ESLint
passed 4/4, with 350/350 tests in 73 files. The build output was redirected
to a private temporary directory. The [earlier report](20261221-unified-persistence.md)
records the earlier scope. The current CI also passed `make vet`, `make test`,
`make test-full`, build profiles and a production image.

## Findings and limits

A prior native run returned HTTP 503 on MariaDB/FS file reads. Core has a
regression test reproducing eviction between metadata verification and byte
cache insertion. RC5 rechecks authorization and immutable object identity
before returning the uncached result. The original 503 is consistent with
this race, but its exact cause was not independently proven.

Repeated comparisons against v1.3.1 found PostgreSQL throughput 14.3–19.7%
lower, SQLite between -0.4% and +4.8%. Each sample used two workers for
30 seconds. PostgreSQL used more SQL reads per request, CPU and peak RSS.
The mixed workload does not isolate the cause. See the Core report for
latencies, counters and raw measurements.

MinIO is a real S3-compatible server. AWS S3 was not tested because no
explicit disposable bucket and credentials were configured. A synthetic
next Atlas revision passed on all three dialects. No subsequent released
revision exists in the tested history. Fresh WEB-038 process-crash recovery
was not run. Historical evidence does not establish that scenario for RC5.
