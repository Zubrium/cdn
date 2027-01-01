# Shop Engine verification

Scope: Shop acceptance ledger on branch `readiness-coordinator-empty-deps-20261208`.
**10/10 independent scenarios passed** for the listed contracts. This does not
establish whole-system readiness or live GitHub App authentication.

## Live run

Run `shopqa-20261216-78436` used the current checkout, real PostgreSQL 16,
Core filesystem objects, Coordinator, Website ZIP import and Admin in Chromium.
The opt-in `full,shop_qa` test server simulated only GitHub App installation
lookup and token exchange. GitHub release metadata, asset redirects and ZIP
downloads used real GitHub. The test transport substituted the local GitHub CLI
credential for API reads. Production GitHub App installation credentials and
permissions remain unverified.

The explicitly authorized [test repository](https://github.com/docup1/test)
contains the feature sources and CI. Releases
[shop-v1](https://github.com/docup1/test/releases/tag/shop-v1),
[shop-v2](https://github.com/docup1/test/releases/tag/shop-v2),
[shop-v3](https://github.com/docup1/test/releases/tag/shop-v3) and
[shop-v4](https://github.com/docup1/test/releases/tag/shop-v4) passed
[CI v1](https://github.com/docup1/test/actions/runs/49918989700),
[CI v2](https://github.com/docup1/test/actions/runs/49923042014),
[CI v3](https://github.com/docup1/test/actions/runs/49923458509) and
[CI v4](https://github.com/docup1/test/actions/runs/49923891388).
The article imports the independently versioned button library.

- SHOP-009 — imported document, article and button ZIPs, created a parent and
  inherited child, enabled automatic button updates, scanned the next release.
  Both previews pinned button 1.0.1. Confirming child before parent saved the
  parent first and produced two ready snapshots. A process restart preserved
  both snapshots and the import idempotency key returned the same workflow.
  Repeated confirmation returned the same workflow without new snapshots.
  A concurrent parent edit produced `snapshot_changed`; an unsaved parent
  blocked its child. Router route list remained empty. PASS.
- SHOP-010 — Chromium registered and checked the source, imported both features,
  saved the update policy, reviewed the proposed configuration, exercised
  discard cancel/confirm and draft validation, and confirmed both pages in
  reverse order. Chromium displayed conflict and blocked states. Mobile
  390px had no horizontal overflow. PASS.

Commands and supplementary checks

- From `workers/github`, `SHOP_QA_LIVE_RELEASE=1
  SHOP_QA_GITHUB_TOKEN="$(gh auth token)" go test -count=1 -run
  '^TestLivePublicRelease$' -v .` passed against real release assets.
- From each of `engines/shop`, `workers/github` and `main`:
  `go test ./...`, `go vet ./...`, `go build ./...` passed. The same
  commands with `-tags=full` passed in `main`.
- `go test -tags='full shop_qa' -count=1 -run
  '^TestShopQAValidateEnvironment$' -v ./internal/command` and
  `go vet -tags='full shop_qa' ./internal/command` passed in `main`.
- The equivalent browser flows were run manually with Playwright.
  `tests/qa/shop-browser.cjs` provides opt-in phases for a fresh disposable
  run. Its `conflict-view` phase was also run successfully against the
  retained stand. Set `SHOP_QA_DIR`, `SHOP_QA_ADMIN_URL` and
  `SHOP_QA_BROWSER_PHASE` explicitly. Write phases additionally require
  `SHOP_QA_BROWSER_WRITES=1` and the matching prepared scenario.
- From `frontend`, Admin typecheck, test (330/330, 71 files), and
  `pnpm lint` passed. Vite production build passed with a new run-owned
  `--outDir` under the QA directory.

## Isolation and lifecycle

Preflight declared container `zubrium-shopqa-20261216-78436-postgres`,
network `zubrium-shopqa-20261216-78436-net`, database
`zubrium_core_qa_shopqa-20261216-78436`, PostgreSQL port 25483,
Admin port 25484 and Router port 25485, all bound to loopback. PostgreSQL
data was tmpfs. There were no S3 buckets or persistent Docker volumes.
Run-owned files, object storage, staging, credentials, build output and logs
reside under `/tmp/shop-qa-20261216T221659Z-78436` (0700). The
`postgres:16-alpine` image was pulled for this run.

The user requested access to the live Admin. The run is intentionally retained
for that access, with its container, network and directory still present.
Cleanup has **not** been performed. Stop only the verified run-owned process
and remove only the labeled run-owned resources after the user finishes.
Never publish the temporary credentials in this evidence.

Earlier static checks in `pkg`, `engines/website` and
`presentation/admin/shop` passed in the preceding Shop change. Their
implementations were unchanged in this follow-up.
