# Core repository layout verification

- Core source commit `6c48e48`, tag `v0.1.0`. The module path and
  `presentation` API remain unchanged.
- Core `python3 tests/run.py unit` and `e2e` passed locally with 193 and
  60 registered top-level entries respectively. External PostgreSQL and S3
  cases can skip without disposable credentials.
- `python3 tests/run.py lint` and `go build ./...` passed. The
  [Core integration CI](https://github.com/Zubrium/core/actions/runs/50500770336)
  passed with PostgreSQL. The manual real-S3 job was skipped.
- CDN `make test test-full vet build-full` passed. Python QA discovery passed
  82/82 tests. Coordinator, Core cache and concurrency unit selectors passed.
- CDN QA copies the pinned module to a temporary directory before applying
  the test overlay because Go does not support replacing files in GOMODCACHE.
  The copy is removed after each invocation.
