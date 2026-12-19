# External Core integration

CDN `dev_v2` uses `github.com/Zubrium/core v1.1.1` from the Go module
proxy. The embedded Core source, its duplicate specifications and its
centralized test overlay were removed. The Core repository owns its tests,
migrations, specifications and release tags. CDN owns the public facade
boundary checks and composition tests.

## Verification

- Published Core: `go test -count=1 github.com/Zubrium/core/...` passed
  with default local fixtures. PostgreSQL integration tests requiring
  credentials were skipped. S3 used the protocol test server.
- CDN `main`: `go test -count=1 -tags=full -overlay=$O ./...`,
  `go vet -tags=full -overlay=$O ./...`, `go build -tags=full ./...`
  passed. `$O` was produced by `python3 tests/go-overlay.py`.
- Go test, vet and build passed for the other local modules, including
  the separate `tests/e2e` Go module. Optional Docker and external service
  scenarios were not enabled.
- Architecture linter and its tests passed. Python QA tests passed 82/82.
- The independent Core repository has a PostgreSQL integration workflow
  and an opt-in real S3 job. The latter requires a dedicated disposable bucket
  and repository secrets. CI results are tracked in GitHub Actions.

Core integration scenarios requiring PostgreSQL or real S3 remain unverified
locally. Their previous pass states are not evidence for the new dependency.
