# Tests

`go/` mirrors Go package paths from the repository root. These tests remain in
their original Go packages through `go test -overlay`; this preserves access to
package-private symbols and `internal` imports without production-only exports.
Use `make test`, `make vet`, or `make coverage` from the repository root. A
plain `go test ./...` does not include the centralized tests.

`node/featurehost/` contains public feature runtime tests. Run `pnpm test`,
`pnpm lint`, and `pnpm build` from `frontend/`. Product configuration is tested
through the headless HCL acceptance workflow.

Integration tests require their explicitly configured disposable services.

Standalone-тесты Core выполняются в репозитории Core. В CDN остаются проверки продуктовой интеграции и собственных адаптеров.
