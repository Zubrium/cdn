# Headless local verification: 397c2e0

Core `v3.0.0-rc.6`; Crico `v0.1.2`. Runtime changes since the earlier
browser evidence include telemetry redaction prefilters. This local run did
not exercise a live browser or production services.

| Check | Result |
| --- | --- |
| 14 workspace modules: `go test ./...`, `go vet ./...`, `go build ./...` | 42/42 |
| Standalone `tests/e2e` with `GOWORK=off`: test, vet, build | 3/3; 34 live subtests skipped, 18 parent tests passed |
| `main` full, router, devfixtures: test, vet, build | 9/9 |
| `make lint` | PASS; architecture checked across 15 modules |
| `frontend/`: `pnpm test`, `pnpm lint`, `pnpm build` | 3/3 tests, lint and build PASS |
| `go test -race ./pkg/observability`, `go vet ./pkg/observability` | PASS |
| Redaction comparison | PASS for all combinations of 19 parts and three separators |

On Apple M4, `BenchmarkRedactValue` measured 1873 ns and 15 allocations for
the reference `resource_interactive`, versus 30.70 ns and zero allocations
with the prefilter. A colon containing example measured 3181 ns versus
2137 ns. These are local microbenchmarks, not end to end throughput.

The standalone E2E suite targets the removed Admin and is not the headless
browser acceptance. Its skipped scenarios cannot be counted as passes.
Core release capacity and CDN product calibration remain separate gates.
