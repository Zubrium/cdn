# Module data storage verification

Core [v1.3.1](https://github.com/Zubrium/core/tree/v1.3.1), commit
`2cc40b2a3cd7a6eaa083318cfa3a1382574d3655`. CDN branch `dev_v2`.

| Command / scenario | Result |
| --- | --- |
| Core `python3 -B tests/run.py unit` | PASS, 202 entries |
| Core `python3 -B tests/run.py lint` | PASS |
| Core `python3 -B tests/run.py e2e` | Exit 0, 66 entries discovered; optional services and benchmark can skip |
| Core `GOFLAGS=-race ... unit --run 'EngineData\|SQLiteWriterGate'` | PASS |
| Core `GOFLAGS=-race ... e2e --run ModuleDataModesSQLite` | PASS |
| Core `GOFLAGS=-race ... e2e --run ModuleDataModesPostgres` | PASS, PostgreSQL 17.5 |
| Core `go test ./...`, `go vet ./...`, `go build ./...` | PASS |
| Core GitHub Actions Go, Atlas, integration | PASS, [Go](https://github.com/Zubrium/core/actions/runs/50802651536), [Atlas](https://github.com/Zubrium/core/actions/runs/50802651566), [integration](https://github.com/Zubrium/core/actions/runs/50802651614) |
| Core GitHub Actions load | 4/4 PASS, [workflow](https://github.com/Zubrium/core/actions/runs/50802645807) |
| Core opt-in SQLite and PostgreSQL benchmark | PASS, 0 unexpected errors in final profiled runs |
| CDN `make -C main vet`, `test`, `test-full`, `test-dev-fixtures` | PASS |
| CDN `make -C main build build-full build-router build-dev-fixtures` | PASS |
| CDN Python QA discovery | PASS |
| CDN focused race, module declarations, limits, sessions | 5/5 PASS |
| CDN `TestWebsiteIntegrationPersistenceBoundary/WEB-018` | PASS |
| CDN `TestContentPublicationDeliveryRestart` | PASS |

Core shared tests cover scoped access, TTL, CAS, ABA, bytewise pagination,
selectors, batch rollback, restart and SQL absence. SQLite writer contention
initially caused occasional SQLITE_BUSY. The final Core queues local writers
within the configured busy timeout. The final profiled runs had zero errors.

The CDN restart test required the current document-shell digest in its fixture
and a single close per runtime. Both were corrected before the passing rerun.
The integration environment used a private PostgreSQL cluster and a local
S3rver emulator. WEB-018 and restart exercised real Core and PostgreSQL; S3
bucket policy responses came from the existing test proxy. No real AWS S3,
Docker Compose or browser acceptance was run. Core performance methodology,
CPU/heap limitations and lock measurements are in the
[Core report](https://github.com/Zubrium/core/blob/v1.3.1/docs/MODULE-DATA-PERFORMANCE.md).

The v1.3.1 patch fixes the tagged load-harness fixture after CI caught its
old revision literals. Load-harness vet, tests and benchmark smoke passed.

The [run manifest](20261221-module-data-manifest.json) lists the exact
disposable resources. Before shutdown, all 80 databases existed and had zero
active connections. The private PostgreSQL cluster and S3 emulator were
stopped, ports 54223 and 60358 were verified closed, and the exact run
directory was removed. No other database or container was changed.
