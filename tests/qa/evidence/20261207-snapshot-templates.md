# Snapshot lifecycle and template library follow-up

## Checkout and scope

- Date: 2026-12-07.
- Source checkout: branch `dev_v2`, base commit `7a693c2`; results apply to the current worktree changes listed by `git status` during this run.
- Acceptance denominator: 5 independent scenarios in `tests/ACCEPTANCE-MATRIX.md` (`SNAPSHOT-CFG-001`, `SNAPSHOT-LIVE-001`, `TEMPLATE-NAV-001`, `TEMPLATE-WORKSPACE-001`, `TEMPLATE-REVISION-001`).
- The run is scoped to the Website snapshot finalization service identity and the independent Admin page-template route. It does not update the earlier product-wide baseline denominator.

## Disposable resource inventory and safety boundary

This run reuses only the explicitly disposable local Compose stack created for Website Engine QA. It does not access the working Vitasil stack, any external database/bucket, or any other Docker resource.

| Resource | Exact identity | Planned use / cleanup |
| --- | --- | --- |
| Compose project | `website-engine-20261206-79ac6fce` | Recreate only service `app`; keep stack available after QA. |
| App container | `we-20261206-79AC6FCE-app` | Stop/recreate this exact container to load the current checkout binary; preserve mounted data. |
| Docker image | `website-engine-local:20261206-79AC6FCE` | Rebuild from the run-owned `/tmp/website-engine-20261206-79AC6FCE/Dockerfile` and current checkout binary. |
| Network | `we-20261206-79AC6FCE-net` | Reuse unchanged; do not remove. |
| External named volume | `we-20261206-79AC6FCE-data` mounted at `/var/lib/zubrium` | Preserve unchanged; disposable SQLite database is `/var/lib/zubrium/core.db`, file objects are `/var/lib/zubrium/objects`. Do not remove. |
| Host ports | `127.0.0.1:18180` (Admin/API), `127.0.0.1:18181` (public Router) | Reuse after checking that the exact Compose app owns both listeners. |
| Private run directory | `/tmp/website-engine-20261206-79AC6FCE` | Reuse only run-owned `.env`, `config.yaml`, bootstrap file, Dockerfile and binary. Keep credentials mode `0600`; do not print or commit. |
| Isolated image context | `/tmp/website-engine-20261206-79AC6FCE/image-context-snapshot-templates-2c30722e` | Contains only the current checkout binary and Dockerfile; no configuration or credentials. |
| QA principal | `3fa0da9c-9f76-4b5e-a3e7-e8d3ebd360c0`, grant `features:2` | Created in the disposable SQLite system and verified by login; retained as the configured Website service identity so the stack remains operational. |

No volume, database, network, unrelated container, object, route, or other user data is deleted. This existing disposable stack is intentionally left running after verification.

## Results

| Scenario | Input / command | Expected | Result |
| --- | --- | --- | --- |
| SNAPSHOT-CFG-001 | `go -C main test -overlay=/tmp/website-engine-20261206-79AC6FCE/overlay.json -count=1 -run '^(TestWebsiteEngineRequiresDedicatedServiceCredential\|TestResolveObservabilityExample\|TestWebsiteBuildRequiresServiceCredentialWithoutSiteConfiguration)$' ./internal/config` | Website-enabled production plans reject a missing Website service credential and accept a separately configured identity; dev fixtures keep their explicit fixture path. | PASS, exit 0. `main` default and `full` test suites also pass after correcting the stale build-plan regression test. |
| SNAPSHOT-LIVE-001 | Disposable Compose full binary; service principal `3fa0da9c-9f76-4b5e-a3e7-e8d3ebd360c0`, grant `features:2`; inspect workflow and snapshot/page/route APIs after the live fork and a second child creation. | Finalizer succeeds; child reaches `ready`; parent stays unchanged; latest pointer advances; no Content task or Router target mutation. | PASS. Workflow `2cda9e5f-3491-479d-93d7-744725a863f1` is `succeeded`; `snapshot.fork.start` and `snapshot.fork.finalize` both succeeded in one attempt after the Website identity was fixed. Root `327141e2`, parent `b6d2a5a5` and child `2c4431a3` are all `ready`; the source page latest pointer is `2c4431a3`. Parent revision/digest remained `51` / `3788ecd2…45a9bf` across child creation. Router route `e0825379` remains the only route (`/`, active, revision `2`, same core-file target and `attachment` disposition). |
| TEMPLATE-NAV-001 | Admin unit tests for `features:1` and `features:2`; live browser opened `/admin/site/templates?snapshot=old&page_id=6dd74724-ea01-4b08-bc8e-1c3c2ce1cd57`. | Read user gets the navigation entry; write user sees it in Management after Page editor; route is explicitly behind the `features:1` guard; old snapshot/page query does not leak into template navigation. | PASS. `AppShell.test.tsx` verifies both access levels and order; `router.tsx` registers the route under `RequireGroup(group="features", level=1)`. Live page loaded independently of the stale workspace query; page-editor navigation did not include either stale parameter. Browser console reported 0 errors. |
| TEMPLATE-WORKSPACE-001 | Live browser creates a blank template, opens its create-page CTA, then creates a page from the selected template. | Strict Website config is accepted; template library has no snapshot dependency; link carries only template identity; created page has a ready root. | PASS. `POST /api/admin/templates` returned `201`; request config contained `format_version:3` and omitted unsupported `kind`. CTA was `/admin/site/pages?create=1&template_id=d0ec15cd-b200-435b-be17-8b1333f854fc`. `POST /api/admin/pages` returned `201`; page `b89685be-7047-4a60-980a-b78bc46e61ac` has latest root `5b998374-9503-4aee-9f8b-7e61e75fdec9` in `ready`. |
| TEMPLATE-REVISION-001 | `TestPageTemplatesCRUDAndApplyMaterializesExactRevision` under the global-revision memory store (Core sequence begins at `7`); live browser re-reads and creates from the template after rebuilding current binary. | Public revision is template-local; list/detail agree with create; update increments it; stale update conflicts; page creation records exact selected template revision. | PASS. RED first showed create revision `1` but list revision `8`; fixed code keeps public `1`, increments to `2`, retains Core record CAS independently, rejects stale update/delete and records provenance. Live GET/list showed revision `1`; create-page request sent `template_revision:1`; new ready snapshot records `template_source.template_revision:1`. |

### Build, runtime and safety checks

- Commands: `go -C engines/website test -overlay=<run>/overlay.json -count=1 ./...`, `go -C engines/website vet ./...`, `go -C engines/website build ./...`; all **3/3 PASS**.
- Commands: `go -C main test -overlay=<run>/overlay.json -count=1 ./...`, `go -C main vet ./...`, `go -C main build ./...`, then the same three commands with `-tags=full`; all **6/6 PASS**. The first run exposed one stale config test which expected Website to start without its required service credential; the expectation was updated and the full suites then passed.
- Admin from `frontend/`: `pnpm --filter @website-engine/admin typecheck`, `pnpm --filter @website-engine/admin test`, `pnpm --filter @website-engine/admin build`, `pnpm lint`; all **4/4 PASS**. Vitest: **315/315 tests, 68/68 files**. React server-renderer `useLayoutEffect` warnings remain pre-existing and did not fail tests.
- QA setup: `python3 -m unittest discover -s tests/qa -p 'test_compose_acceptance_helpers.py'` — **14/14 PASS**; `node --check tests/e2e/setup.mjs` and `bash -n tests/qa/run-website-router-e2e.sh` — both PASS.
- Full binary was cross-built with `GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go -C main build -tags=full`, copied only into the run-owned image context and rebuilt as `website-engine-local:20261206-79AC6FCE` (image `sha256:b65c45d3…c8cad45e2`, Linux/arm64). Exact container `we-20261206-79AC6FCE-app` was recreated; the SQLite volume was preserved. Healthcheck is `healthy`, `/healthz=204`, `/readyz=204`; Admin/API `127.0.0.1:18180`, Router `127.0.0.1:18181`.
- Earlier in this run, a Darwin binary was accidentally placed in the Linux container and exited `126`; logs identified the executable format mismatch. It was replaced by the Linux/arm64 binary before acceptance continued. No product records were deleted or reset.
- The run-specific Compose service/container/image were not cleaned up because this disposable Admin/Router stack remains available for the user to test. No external database, bucket, existing volume, user data or Vitasil resource was accessed or stopped. The mounted disposable volume `we-20261206-79AC6FCE-data` remains intact.
- No secrets are recorded in this evidence. The run `.env` and config remain outside Git with mode `0600`.

### Final scenario denominator

**5/5 focused scenarios PASS.** This evidence covers only the snapshot-fork service identity, template library separation, template revision consistency and page creation flows listed above. It does not update or replace the historical product-wide denominator; other MVP/release acceptance areas remain governed by their own current-checkout evidence.
