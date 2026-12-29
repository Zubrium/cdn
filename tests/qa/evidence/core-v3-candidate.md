# Core v3 CDN candidate

The readiness branch uses Core `6478bc3` through a pinned Go pseudo-version.
The production branch remains on its verified v2 dependency. No stable v3
release or physical MultiZone verification is claimed.

| Check | Result |
| --- | --- |
| `go test ./...`, `go vet ./...`, `go build ./...` in each module with the centralized test overlay | 60/60 commands, 20/20 modules |
| `go test -tags=full ./...`, `go vet -tags=full ./...`, `go build -tags=full ./...` in main | 3/3 |
| `go test -race ./internal/config ./internal/composition` in main | PASS |
| Admin typecheck, test, ESLint and build from frontend | PASS, 351/351 tests in 74 files |
| Signed primary authority | Local mTLS test covers valid, wrong challenge/resource, missing fence, expiry, unknown endpoint, generation rollback, signature and size rejection |
| Sharding navigation | Local test covers configured read/write, revoked and unrelated groups |
| Published Core RC acceptance | 0/24; RC not published |

The previous [Compose](https://github.com/Zubrium/cdn/actions/runs/52552987827)
and [persistence](https://github.com/Zubrium/cdn/actions/runs/52552987691) runs
passed on `0ab3c7e`. The [browser run](https://github.com/Zubrium/cdn/actions/runs/52552987610)
failed UI-POL-004 after an HTTP 503 on the global sharding-permissions
request. The candidate removes that global request and derives navigation
visibility from the authenticated session response. Server authorization remains
mandatory on the sharding page and operations. A fresh browser run is required.
