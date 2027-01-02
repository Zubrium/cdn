# Headless configuration status

Admin UI and its HTTP presentation have been removed. Manage product
resources through Crico HCL and the private mTLS Configuration RPC.
[Operator guide](HEADLESS-CONFIGURATION.md) ·
[Headless acceptance](../tests/qa/evidence/headless-rc6-297992d.md).
The historical Admin checklists below do not describe the current interface.
Product capacity and release acceptance remain open.

## Historical implementation records

## Current feature-tree acceptance

- [ ] Verify hosted disposable feature-tree sandbox and browser results for the consolidated checkout.
- [ ] Complete integration-only Website ledger scenarios. See [local evidence](../tests/qa/evidence/feature-tree-consolidation.md).

# Active release blockers

## Core v2 release

- [x] Verify paired comparison, peak and endurance at the documented rates.
- [x] Pin v2.0.1 and verify CDN integration on dev_v2.
- [ ] Repeat two hours with host disk telemetry on SQLite/MinIO before recommending 80 RPS sustained. The 80 RPS endurance run reached p99 of 251 ms.

See [QA report](QA_REPORT.md) for current evidence.

## Unified persistence acceptance

- [x] Run full Website/Router/worker browser acceptance with the isolated mTLS executor and pinned worker images.
- [x] Verify Loader-to-Content, prerender/Router publication and feature-provider browser flows on disposable resources.
- [x] Verify all six native CDN backend combinations and PostgreSQL connection loss/recovery.
- [x] Verify WEB-038 crash, gated readiness and idempotent restart recovery on the pinned Core release.
- [x] Profile individual operations and remove redundant PostgreSQL CAS reads.

Follow-up investigations beyond the specified S3-compatible and Atlas tests

- [ ] Investigate the remaining 11.3–14.4% mixed PostgreSQL throughput regression. Its cause is still unconfirmed.
- [ ] Verify a subsequent released Atlas revision when one exists. The synthetic next revision passed on three dialects.
- [ ] Run an additional AWS S3 interoperability check when a dedicated disposable bucket and credentials are available. The required S3-compatible suite passed on MinIO.

See [verification evidence](../tests/qa/evidence/unified-persistence-rc6.md) and the [Core report](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md).

## Website snapshots and standalone template library — current checkout

- [x] Prove the snapshot-fork worker authenticates with the dedicated Website service principal (`features:2`) and reaches `ready` on a disposable full-profile system; assert parent immutability, page latest pointer and absence of Content/Router side effects.
- [x] Keep Website and Content service credentials independently required and documented in every Website-enabled profile and Compose/E2E setup.
- [x] Keep `/site/templates` outside the snapshot workspace and expose it in «Управление» beside the page editor; verify reader/write navigation, the route's `features:1` guard, stale snapshot query isolation and snapshot-free page creation in a real browser.
- [x] Separate public template revision from Core's global storage revision; verify create/list/detail/update/apply CAS behavior using a non-zero global Core revision.
- [x] Update the module architecture and Website template specifications, then record current-checkout evidence in the [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), [QA report](QA_REPORT.md), and [focused evidence](../tests/qa/evidence/20261207-snapshot-templates.md).

All five focused scenarios in the follow-up matrix have fresh evidence for this checkout; detailed commands and limitations are recorded in the focused report. Historical snapshot/browser acceptance alone does not prove the Website service-credential contract, template route isolation, or template revision consistency.

## Page template v2: typed fields and multi-page application

- [x] Add strict typed page-field schema/value validation for `text`, `textarea`, `number`, `boolean`, `select`, and `url`; preserve false/zero and explicitly read-upcast stored template v1 records.
- [x] Copy custom-field schema/value data from a template or a ready source page into each target page snapshot under its own `page_id`; verify existing snapshots do not change when the source template is edited.
- [x] Keep page fields editor-only, separate from SEO, feature arguments, Content and public runtime; expose the page-level editor and template controls without a generic Settings tab in the page editor.
- [x] Add opt-in multiple-page template apply with a complete per-page preview, exact template revision and parent snapshot CAS, unique per-page idempotency keys, and independent result/error rows.
- [x] Synchronize the Website spec, Admin workspace spec, OpenAPI, shared Go DTOs, Admin TypeScript validation, UI and Website acceptance ledger.
- [x] Run focused Website unit acceptance, full `engines/website` test/vet/build, Admin typecheck/test/build/ESLint, and the isolated browser UI/client flow; retain the mock API limitation in the [evidence](../tests/qa/evidence/20261207-page-templates-v2.md).

The focused template follow-up is **3/3 independent scenarios PASS**. Browser confirmation used an in-memory Playwright API fixture; it is not evidence of live API/DB integration. Commands and exact outcomes are recorded in the [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) and [QA report](QA_REPORT.md).

## Page templates v3: complete site-shell snapshot — current checkout

- [x] Store the complete editable shell in each new/current template revision and include it in validation and the digest; keep stored v1/v2 readable without implicit migration.
- [x] Add an explicit per-template v1/v2 migration that pins the template revision and current global-shell draft revision/digest, preserves page/custom-field state, and commits by CAS.
- [x] Keep page-template materialization page-scoped; add a separate preview/CAS action to copy a template shell into the global draft and leave publication as a distinct explicit workflow.
- [x] Align Website/application, scoped Core capability, static bus operation, HTTP adapter, OpenAPI, Admin runtime schema/types and the template editor tabs «Страница / Оболочка / Поля».
- [x] Reuse the visual shell tree/head editor in templates; verify CSS media selection, picker cancellation, prior selection preservation, migration preview, promotion preview, unsaved-change protection, keyboard navigation and visible focus.
- [x] Fix responsive min-width overflow in the template dialog and nested shell editor; verify at `390×844` dark and `1280×900` light.
- [x] Run focused application/HTTP acceptance, test/vet/build for all five directly affected Go modules (`engines/website`, `pkg`, `presentation/admin/sites`, `workers/prerender`, `main`; plus `main -tags=full`), Admin typecheck/test/build/lint and isolated browser fixture flow; record denominator and evidence in [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) and [evidence](../tests/qa/evidence/20261207-template-shell-v3.md).

Template-shell follow-up: **6/6 independent scenarios PASS**. Browser API routes were in-memory fixtures; live HTTP/PostgreSQL/S3 publication acceptance is not claimed. Global-shell fan-out and stale-activation remain open below.

## Global Website document shell — current checkout

- [x] Add a system-wide typed visual tree for ordered `head` and semantic `body`; keep page SEO per-page and CSP/runtime/system markers system-owned; validate escaping, allowlists, marker placement, asset MIME/SRI and limits.
- [x] Store shell draft/published revisions through Website's scoped Core capability with CAS, idempotency, exact digest pins, Admin permissions and HTTP/OpenAPI/TypeScript contracts.
- [x] Pin shell revision, digest, tree and immutable asset references in build identity/plan; render route-scoped CSS/JS/media and hydratable feature markup; reject stale shell activation immediately before Router CAS.
- [x] Add Admin visual editor, keyboard ordering, local preview, unsaved-change protection, explicit publication/status/retry, and the scoped media picker for CSS/verified scripts/icons/images.
- [x] Run focused Go and Admin checks plus isolated mocked browser flows for editing, partial publication results, retry, CSRF, responsive layout, media cancellation, MIME filtering, injected lookup failure and preservation of the prior selection. See [shell QA evidence](../tests/qa/evidence/20261207-site-document-shell-publication.md).
- [x] Run disposable PostgreSQL/S3 acceptance with the `full,website_acceptance,website_orchestration_acceptance` build tags for shell publication fan-out across configured routes and for a newer-shell publication before an older activation; verify Router CAS and exact run-resource cleanup. See [integration evidence](../tests/qa/evidence/20261207-site-shell-integration.md).

Current shell scope is **9/9 independent scenarios PASS**. This acceptance used a deterministic test build workflow with real disposable PostgreSQL/S3, Coordinator task handlers, Core artifact storage and Router CAS; it does not claim the separate Docker/mTLS worker lifecycle acceptance, which remains tracked in the worker operational section.

## Feature providers — UI-kit and public API packages

- [x] Add strict manifest v3 `placement`/`provider` roles while keeping v2 placement-only; reject provider placement and undeclared dependency exports.
- [x] Resolve transitive provider version/API/export constraints deterministically; preserve compatible prior locks and reject cycles, missing builds and digest drift.
- [x] Pin both shared UI-kit and public API providers in snapshot dependency locks; include the closure and lock in build identity and verify exact packages again before prerender.
- [x] Pass locked provider descriptors to SSR and browser hydration; keep providers out of page placements, share one provider instance per artifact and expose each consumer's declared exports only.
- [x] Bound anonymous provider requests to exact manifest HTTPS origins, omit credentials, restrict methods/headers and propagate placement cancellation; keep prerender network-isolated.
- [x] Show provider role/API/dependencies in Admin and exclude provider packages from page placement choices.
- [x] Add real ZIP fixtures for a UI-kit shared by two placements and a public API package shared by two placements; preflight them and exercise SSR/hydration, origin restrictions and cancellation.
- [x] Synchronize feature-runtime spec, OpenAPI snapshot lock, Admin contracts and independent acceptance scenarios.
- [x] Run the worker in a run-scoped Docker/mTLS sandbox and verify the assembled immutable Router artifact in a real browser. Hosted disposable Compose run 47966512776 passed for 2/2 pages and 2/2 Lighthouse routes; exact source SHA, resource cleanup and findings: [provider Compose/browser evidence](../tests/qa/evidence/20261208-feature-provider-compose.md).

Focused provider unit/contract acceptance is **9/9 independent scenarios PASS**, with shell compatibility **1/1**. Production sandbox/browser acceptance is **1/1 scenario PASS** across two pages/routes. See [provider evidence](../tests/qa/evidence/20261207-feature-providers.md), [Compose/browser evidence](../tests/qa/evidence/20261208-feature-provider-compose.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), and [QA report](QA_REPORT.md).

## Core local storage

- [x] Явный выбор PostgreSQL/SQLite и S3/FS; все четыре конфигурации разрешаются независимо.
- [x] SQLite schema, Core repositories, Coordinator, cache invalidation, recovery и process locks подключены через Core persistence boundary.
- [x] FS storage подключён к Runtime; create/read/range, staging, restart и локальная process exclusion приняты.
- [x] Операторские SQLite backup/restore команды проверены; процедуру парного snapshot SQLite+FS фиксирует [спецификация](https://github.com/Zubrium/core/blob/v1.2.0/spec/SPEC-local-storage-target.md).
- [x] Завершить `test`, `vet`, `build` отдельно для всех 21 Go-модуля и `main -tags=full`; сохранить текущие результаты в [QA report](QA_REPORT.md) и [evidence](../tests/qa/evidence/20261205-core-local-storage.md).

Свежая целевая приёмка всех четырёх сочетаний прошла на checkout `readiness-20261123`, `b5da106`, 5 декабря; детали, знаменатель и disposable resource cleanup — в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и [evidence](../tests/qa/evidence/20261205-core-local-storage.md). Более старые результаты PostgreSQL/S3 и DEPLOY-COMPOSE-001 относятся к SHA `451df724ec16df569d906150cd93fceb97e2b94d` и учитываются только для неизменённого кода.

## Последняя проверка deployment gate на прежнем baseline

- Run: [Compose acceptance 47542283641](https://github.com/Zubrium/cdn/actions/runs/47542283641), GitHub-hosted Ubuntu 22.04; verified checkout `451df72`.
- Результат выше подтверждает deployment gate только для baseline `451df72`; Compose на текущем checkout после Core storage изменений не запускался.
- Результат: конфигурация, full-profile startup, `/healthz=204`, readiness `204`, mTLS sandbox preflight, один публичный Router listener и `E2E-ROUTER-006` browser smoke — PASS.
- Staging: host `/var/lib/zubrium` → container `/var/lib/zubrium`; `prerender.staging_directory=/var/lib/zubrium/prerender`; UID:GID `1000:1000`, mode `0700`.
- Run-specific ресурсы удалены; cleanup проверил containers, network, volumes, images, Docker context, staging root, временный task root и занятые порты: остатка нет. [Preflight manifest](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt), [cleanup](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt).

Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` не входят в работу и остаются нетронутыми. Предыдущие неуспешные r253/r254/r258 evidence сохранены как диагностика; они не считаются PASS и не заменяют r259.
