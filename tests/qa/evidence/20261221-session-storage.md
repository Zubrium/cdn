# Credential session storage verification

Core commit `c656b8b`, tag `v1.2.0`. CDN uses the pinned module in
`main/go.mod`. The user-facing session API does not accept a storage mode.

| Command or suite | Result |
| --- | --- |
| Core `python3 -B tests/run.py unit` | 197 entries, PASS |
| Core `python3 -B tests/run.py lint` and `e2e` | PASS, private PostgreSQL 17.5, SQLite/FS, S3 mock |
| Core `go test ./...`, `go vet ./...`, `go build ./...` | PASS |
| Core selected session unit and e2e tests with `-race` | PASS |
| `make lint-core-boundary`, `make vet`, `make test`, `make test-full`, `make test-dev-fixtures` | PASS |
| `make build`, `make build-full`, `make build-router`, `make build-dev-fixtures` | PASS |
| `make coverage` | PASS, 52.0% statement coverage |
| `QA_ENV_FILE=<private disposable file> sh tests/qa/run-core-acceptance.sh run` | PASS, pinned Core test/vet/build |
| `go test -tags=full,website_acceptance -run '^TestWebsiteIntegrationPersistenceBoundary$' -v ./cmd/zubrium` with Go overlay | WEB-018 PASS, disposable PostgreSQL and loopback S3 mock |
| `go test -race -overlay=<temporary> -run 'TestAdminPersistentSessionsAcrossRestartAndRevocation\|TestResolveRequiresExplicitEphemeralSessionCapacity' ./internal/composition ./internal/config` from `main` | PASS |
| `python3 -B -m unittest discover -s tests/qa -p 'test_*.py'` | 82 tests, PASS |
| Coordinator, Core cache and concurrency unit runners | PASS |
| Core owner-task, cache reconnect and Coordinator lifecycle runners | PASS, fresh disposable PostgreSQL databases |

The 8/8 CDN session checks are listed in the [acceptance matrix](../../ACCEPTANCE-MATRIX.md).
The HTTP test uses the real Admin adapter and scoped bus with disposable
SQLite and filesystem storage. PostgreSQL tests used a private loopback-only
cluster. No real user data, S3 bucket or production service was accessed.
The optional real-S3 and full browser/Compose suites were not run. The private
PostgreSQL process was stopped, its port was verified closed, and its
run-specific temporary directory was removed.

Core CI: [Go](https://github.com/Zubrium/core/actions/runs/50786568801),
[integration](https://github.com/Zubrium/core/actions/runs/50786568808),
[Atlas](https://github.com/Zubrium/core/actions/runs/50786568647),
[load](https://github.com/Zubrium/core/actions/runs/50786568730).

## Verification after merging the current CDN branch

The merged checkout retains the upstream Core extraction and uses its
`tests/qa/run-core-module-test.sh` runner with Core v1.2.0.

| Command | Result |
| --- | --- |
| `cd main && make vet test test-full test-dev-fixtures build build-full build-router build-dev-fixtures` | PASS |
| `python3 -B -m unittest discover -s tests/qa -p 'test_*.py'` | 82/82 PASS |
| `QA_ENV_FILE=<private> sh tests/qa/run-core-acceptance.sh run` | PASS, 197 unit and 63 e2e test entries, lint, vet and build |
| `sh tests/qa/run-core-red.sh integration` | CORE-001 PASS |
| `sh tests/qa/run-coordinator-red.sh lifecycle` | PASS |
| `sh tests/qa/run-core-cache-integration.sh` | CACHE-015 PASS |
| Core cache, Coordinator and concurrency unit runners | PASS |
| `go test -tags=full,website_acceptance -overlay=<temporary> -count=1 -run '^TestWebsiteIntegrationPersistenceBoundary$' ./cmd/zubrium` from main | WEB-018 PASS |
| Focused CDN session and configuration tests with `-race` | PASS |
| `cd main && make coverage` | CDN 52.0%, Core 74.1% statement coverage |

The [run manifest](20261221-session-merged-manifest.json) lists 88 disposable
databases on PostgreSQL 17.5, the loopback port and the temporary root.
Atlas 1.3.0 and in-process S3 mocks were used. No physical buckets, containers
or volumes were created. Before shutdown, PostgreSQL reported zero other
client connections. The server stopped, the port was closed, and the
run-specific directory was removed. Real S3 and full browser/Compose suites
were outside this verification.
