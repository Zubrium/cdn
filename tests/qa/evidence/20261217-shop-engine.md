# Shop Engine verification

Scope: current working tree on `readiness-coordinator-empty-deps-20261208`.
The Shop ledger has 10 independent input/result scenarios. Eight have local
unit evidence. SHOP-009 and SHOP-010 remain unrun.

Commands executed successfully

- From each of `pkg`, `engines/shop`, `workers/github`, `engines/website`,
  `presentation/admin/shop`, and `main`: `go test ./...`, `go vet ./...`,
  `go build ./...`.
- From `main`: the same three commands with `-tags=full`.
- From `frontend`: `pnpm --filter @website-engine/admin typecheck`,
  `pnpm --filter @website-engine/admin test` (330/330, 71 files), and
  `pnpm lint`.
- From `frontend/admin`: `pnpm exec vite build --config vite.config.ts
  --outDir <temporary-directory> --emptyOutDir`. The build ran in a new
  temporary directory. Generated assets were copied without deleting existing
  assets; the tracked HTML entry was updated.
- Go tests use in-memory stores and HTTP fixtures. The composition tests use
  scoped fake bus handlers for update selection and snapshot fork recovery.
  No real GitHub installation, disposable PostgreSQL/storage workflow or
  browser E2E was exercised in this pass.
