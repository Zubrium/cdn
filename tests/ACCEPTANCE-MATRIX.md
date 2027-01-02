## Current headless verification

| Input | Expected | Result |
| --- | --- | --- |
| 15 Go modules and full/router/devfixtures profiles | test, vet, build | 54/54 PASS; legacy live E2E 34 skipped |
| Public feature runtime | test, lint, build | 3/3 tests and lint/build PASS |
| Controlled PostgreSQL promotion | Replay acknowledged data and recover | [PASS 1/1](qa/evidence/headless-promotion-dde66ee.md); 168 requests failed during fault |
| CDN 1/2/4/8 PostgreSQL shards at 600 RPS | Instrumented diagnostic SLO | [1](https://github.com/Zubrium/cdn/actions/runs/53302163730), [2](https://github.com/Zubrium/cdn/actions/runs/53302361371), [4](https://github.com/Zubrium/cdn/actions/runs/53302442348), [8](https://github.com/Zubrium/cdn/actions/runs/53302662166): 0/4 PASS |
| Core release capacity | Peak and endurance on four backends | [In progress](https://github.com/Zubrium/core/actions/runs/53302612916) |
| CDN uninstrumented product capacity | Calibrate rates, then peak/endurance | In progress; no release pass |

[Commands and limits](qa/evidence/headless-local-397c2e0.md). Earlier
candidate results below do not establish acceptance of the current pin.

## Headless candidate: current gates

| Input | Expected | Result |
| --- | --- | --- |
| HCL resource plan/apply, publish and restart | Reconcile without drift; serve the published route | [PASS 1/1](qa/evidence/headless-rc6-297992d.md) |
| Health/readiness and public administrative paths | Private probes ready; public paths return 404 | [PASS 4/4](https://github.com/Zubrium/cdn/actions/runs/53290101628) |
| PostgreSQL/SQLite/MariaDB with FS/S3 | Native persistence | [PASS 6/6](https://github.com/Zubrium/cdn/actions/runs/53286566608) |
| 600 RPS for 900 s, published page and durable Forms | Product SLO | [FAIL](qa/evidence/headless-product-peak-53287188019.md) |
| 480 RPS for 7200 s | Product SLO | Pending; [run](https://github.com/Zubrium/cdn/actions/runs/53287694945) |
| WEB-038 lost acknowledgement in headless mode | Recover without duplicate effects | Not yet established by the headless browser gate |

[Diagnostic profiles](qa/evidence/headless-product-diagnostics.md) do not
replace peak or endurance. Legacy Admin browser results are historical.

# Acceptance matrix

Проверки реализации Core и его нагрузочные сценарии выполняются в репозитории Core. CDN проверяет собственные адаптеры и продуктовую интеграцию.

## Core v3 adoption

[V3-CDN-01 through V3-CDN-24](../openspec/specs/core-v3-adoption/spec.md#приёмка)
remain open for release acceptance. The candidate pins Core `3a18190352cb`.
[Consolidation evidence](qa/evidence/20261229-cdn-consolidation.md) records
the [Compose](https://github.com/Zubrium/cdn/actions/runs/52579348777) and
[persistence](https://github.com/Zubrium/cdn/actions/runs/52579348849) passes on
`569d70d`, and the [browser pass](https://github.com/Zubrium/cdn/actions/runs/52582370827)
on `612a903` after a test-only fix. These do not establish release readiness.

## Hosted baseline before the v3 pin

Use a fresh disposable installation for each combination of PostgreSQL,
MariaDB and SQLite with FS or MinIO. Six cases per row, initially pending.
Each case runs on the pinned CDN dependency. These checks are independent of
the 24 candidate scenarios.

| ID | Input | Required result |
|---|---|---|
| HOST-01 | Two credentials for one principal | Two authenticated sessions with HttpOnly session cookies |
| HOST-02 | Cross-origin logout and logout without CSRF | Exact 403 errors, session stays valid |
| HOST-03 | Restart the product | Both credentials' sessions survive |
| HOST-04 | Revoke only the second credential | Existing session and new login denied, sibling stays valid |
| HOST-05 | Logout, replay original cookie | Cookies cleared, replay denied |
| HOST-06 | Replay committed upload after restart | Same immutable file ID and bytes |

## Unified persistence — Core v1.4.0-rc.6

| ID | Input and expected result | Observed |
| --- | --- | --- |
| CDN-01 | Full profile starts all capabilities | PASS, disposable Compose with mTLS sandbox executor |
| CDN-02 | Login, revocation, CSRF and restart enforce access | PASS, native six-backend matrix and browser access flows |
| CDN-03 | Loader upload and Content publication survive restart | PASS, native upload replay/restart and browser Content publication |
| CDN-04 | Prerender and Router activation complete | PASS, browser publication and separate provider-backed pages |
| CDN-05 | Immutable Forms submission survives restart | PASS, focused native failure/replay and full browser Forms flows |
| WEB-038 | Lose Coordinator acknowledgement, crash product, gate readiness during recovery, replay after restart | PASS, one durable workflow and the same ready build after two restarts |

Result 6/6 aggregate scenarios. The full browser gate passed 34/34 subchecks
across 32 unique IDs. Provider-backed publication ran separately for 2/2 pages
and Lighthouse routes. See [verification](qa/evidence/unified-persistence-rc6.md),
[full browser and WEB-038](https://github.com/Zubrium/cdn/actions/runs/50942993982),
[provider run](https://github.com/Zubrium/cdn/actions/runs/50940533792) and the
[Core matrix](https://github.com/Zubrium/core/blob/v1.4.0-rc.6/tests/PERSISTENCE-ACCEPTANCE.md).

## Module data storage — Core v1.3.1

| ID | Input | Expected and observed |
| --- | --- | --- |
| DATA-CDN-001 | All 9 CDN descriptors | 18 namespaces explicitly persistent |
| DATA-CDN-002 | Missing, unknown or ephemeral mode | CDN registration rejected |
| DATA-CDN-003 | Ephemeral revision in durable bus | Rejected; persistent revision round-trips |
| DATA-CDN-004 | Missing record or byte limit | Configuration rejected |
| DATA-CDN-005 | Website persistence on PostgreSQL | WEB-018 passes |
| DATA-CDN-006 | Lost publication start reply, restart | Original workflow and task reused |
| DATA-CDN-007 | Concurrent later publication | Durable delivery converges |
| DATA-CDN-008 | Restart and credential revocation | Persistent session survives, revocation denies access |

Result 8/8 focused checks passed. Core shared SQLite/PostgreSQL mode tests
also passed under the race detector. See [evidence](qa/evidence/20261221-module-data-modes.md).

## Credential session storage — Core v1.2.0

CDN scope has 8 independent checks, exercised by
`TestAdminPersistentSessionsAcrossRestartAndRevocation` and
`TestResolveRequiresExplicitEphemeralSessionCapacity`. Result 8/8 PASS on
disposable SQLite/FS. Core PostgreSQL and SQLite behavior is verified in the
[pinned Core release](https://github.com/Zubrium/core/blob/v1.2.0/docs/SESSION-STORAGE-VERIFICATION.md).

| ID | Input | Expected and observed |
| --- | --- | --- |
| SESSION-CDN-001 | Missing capacity | Configuration rejected |
| SESSION-CDN-002 | Login from untrusted Origin | HTTP 403 |
| SESSION-CDN-003 | Login with client-supplied mode | HTTP 400 |
| SESSION-CDN-004 | Valid credential | HTTP 201, secure HttpOnly session and separate CSRF cookie |
| SESSION-CDN-005 | Protected request and logout without CSRF | HTTP 200 and 403 respectively |
| SESSION-CDN-006 | Restart with existing cookie | Session remains valid and group access works |
| SESSION-CDN-007 | Logout with valid CSRF | HTTP 204, subsequent session request 401 |
| SESSION-CDN-008 | Revoke exact credential | Previously issued session denied on protected operation |

The merged checkout repeated all 8 checks. PostgreSQL and S3-mock verification
and cleanup are recorded in [the session verification](qa/evidence/20261221-session-storage.md).

The evidence is in [QA_REPORT.md](../docs/QA_REPORT.md#credential-session-storage).

## Core layout verification

Core layout and CDN integration checks are recorded in [the verification report](qa/evidence/20261219-core-layout.md). PostgreSQL passed in Core CI. Real S3 was not run.

## Snapshot lifecycle and standalone template library — checkout `7a693c2`

Этот follow-up имеет отдельный знаменатель **5 независимых input/result сценариев** и результат **5/5 PASS**. Он проверяется поверх ранее принятого baseline и не меняет исторический знаменатель 186/186. Свежий evidence для этого checkout: [snapshot/template follow-up](qa/evidence/20261207-snapshot-templates.md).

| ID | Вход | Ожидаемый результат | Фактический результат |
| --- | --- | --- | --- |
| SNAPSHOT-CFG-001 | Собрать полный build plan с `engine.website`, но без явно заданного `website_api.service_credential_env`/credential; затем повторить с корректным разрешённым credential. | Неполная конфигурация отклоняется до старта; корректная конфигурация принимает Website service identity независимо от Content identity. | PASS: `go -C main test -overlay=<run>/overlay.json -count=1 -run '^(TestWebsiteEngineRequiresDedicatedServiceCredential\|TestResolveObservabilityExample\|TestWebsiteBuildRequiresServiceCredentialWithoutSiteConfiguration)$' ./internal/config`; credential обязателен, валидная Website identity принимается отдельно от Content. |
| SNAPSHOT-LIVE-001 | На именованном disposable full-profile ресурсе аутентифицировать Website service principal с `features:2`, создать ready root, создать child с expected parent revision и дождаться terminal Coordinator result. | Workflow `snapshot.fork.finalize` завершается; child становится `ready`, parent immutable, latest page snapshot указывает на child; fork не создаёт Content copy task и не меняет Router targets. | PASS на локальном disposable Compose `website-engine-20261206-79ac6fce`: workflow `2cda9e5f-3491-479d-93d7-744725a863f1` и `snapshot.fork.finalize` — `succeeded`; root/parent/child `327141e2`/`b6d2a5a5`/`2c4431a3` готовы; page latest указывает на child, Router route `e0825379` `/` и target/revision не изменились. |
| TEMPLATE-NAV-001 | Проверить Admin shell для `features:1` и `features:2` и открыть страницу шаблонов с устаревшим snapshot query. | Reader видит ссылку; для write-пользователя шаблоны стоят в «Управлении» после редактора страниц; direct route явно защищён уровнем `features:1`; template navigation не протаскивает snapshot/page context. | PASS: Admin unit tests проверили ссылку для `features:1` и `features:2`; route зарегистрирован под `RequireGroup(features, level=1)`; живой browser подтвердил порядок и то, что ссылка на редактор страницы не унаследовала старые query-параметры. |
| TEMPLATE-WORKSPACE-001 | Открыть `/site/templates?snapshot=<existing>&page_id=<existing>`, создать шаблон и создать из него страницу. | Библиотека рендерится независимо от snapshot workspace; ссылка создания содержит только `create` и `template_id`; страница получает готовый root snapshot. | PASS: browser `POST /api/admin/templates` → `201`; строгий config без `kind`; CTA `/admin/site/pages?create=1&template_id=…`; `POST /api/admin/pages` → `201`, latest root snapshot `ready`; browser console errors `0`. |
| TEMPLATE-REVISION-001 | Создать шаблон при ненулевой глобальной Core revision; перечитать через list/detail, обновить по его публичной revision, повторить со stale revision и создать страницу по точному `template_revision`. | Публичная версия шаблона остаётся `1`, затем увеличивается до `2`; Core CAS использует свою фактическую запись revision; stale update отклоняется, provenance страницы содержит выбранную версию. | PASS: `TestPageTemplatesCRUDAndApplyMaterializesExactRevision` сначала воспроизвёл `Core revision 8` вместо публичной `1`, после исправления подтверждает list/detail `1`, update `2`, stale CAS conflict и template provenance; live browser повторно создал страницу с `template_revision:1`, root snapshot `ready` и provenance `1`. |

## Typed page fields and explicit bulk template apply — current working tree on `dev_v2`

Этот follow-up имеет отдельный знаменатель **3 независимых сценария, 3/3 PASS**.
Он дополняет прежнюю библиотеку шаблонов: typed page fields, независимое
копирование схемы/значений и opt-in multi-page apply. Сценарии WEB-043/044
добавлены в Website ledger; вся матрица содержит **44/44 покрытых записи** без
пробелов/blocked entries. Команда `tests/qa/run-website-red.sh unit` повторно
проверила ledger и все зарегистрированные unit-сценарии, включая WEB-043/044.
Browser часть использовала Admin из текущего checkout и полностью
перехваченный in-memory API, не рабочую БД/API. Подробные входы, тела запросов,
ограничения и команды: [page templates v2 evidence](qa/evidence/20261207-page-templates-v2.md).

| ID | Вход | Ожидаемый результат | Фактический результат |
| --- | --- | --- | --- |
| TEMPLATE-FIELDS-001 | Создать все шесть видов поля; проверить false/zero и неверные схемы/значения. | Типы и значения сохранены; invalid, missing required, duplicate option, неизвестный select и небезопасный URL отклонены до записи. | PASS: `TestPageCustomFieldsAcceptance/WEB-043`, backend canonicalization; Admin typecheck и 326/326 tests; браузер показал controls и сохранил mock POST с typed schema/value. |
| TEMPLATE-COPY-001 | Создать пустой template, сохранить template с готовой страницы, материализовать новую страницу, затем обновить template. | Обе формы создания копируют custom-field schema/value; target получает независимую копию по `page_id`; сохранение template не меняет готовый snapshot. | PASS: `TestPageTemplatesCRUDAndApplyMaterializesExactRevision/WEB-044`; browser подтвердил blank-template POST и source-page boolean `false` в source-template POST. Реальный service test проверяет материализацию и неизменность существующего page snapshot после template update. |
| TEMPLATE-BULK-001 | Выбрать 3 active/ready страницы, открыть preview, подтвердить; для второй операции вернуть CAS conflict. | До подтверждения нет write-запросов; каждый API вызов использует exact template revision, собственные snapshot ID/revision и idempotency key; конфликт не останавливает остальные страницы, UI показывает три результата. | PASS: Playwright browser на localhost и in-memory API fixture; preview показал три полные пары до/после; A/C завершились успешно, B показала `409`, список результата отразил все outcomes. Это подтверждает Admin UI/client workflow, не live HTTP/API integration; mocked `201` на success отличается от OpenAPI `202`. |

**Результат follow-up: 3/3 сценария.** Отдельно выполнены Website `go test ./...`,
`go vet ./...`, `go build ./...` и Admin typecheck/test/build/full ESLint — все
PASS; результаты и ограничения приведены в evidence и QA report.

## Page-template schema v3 with a full site-shell snapshot — current checkout

Отдельный знаменатель этой итерации — **6 независимых input/result сценариев,
6/6 PASS**: пять application/HTTP acceptance сценариев в Website ledger и один
изолированный Admin browser workflow. Новые ledger-сценарии
`TEMPLATE-SHELL-001..005` покрывают v3 digest, явную миграцию v1/v2, три вида
stale pin, page-only materialization/application и обязательный нулевой shell
revision в HTTP-контракте. После их запуска ledger содержит **50/50 покрытых
сценариев, **50/50 execution PASS** после выполнения ранее зарегистрированного
`SITE-SHELL-STALE-001`; актуальный integration evidence приведён ниже.

| ID | Вход | Ожидаемый результат | Фактический результат |
| --- | --- | --- | --- |
| TEMPLATE-SHELL-001 | Принять v3 шаблон с полным shell и изменить только head entry. | Shell влияет на template digest; у каждого template независимая копия. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-001`. |
| TEMPLATE-SHELL-002 | Явно мигрировать сохранённые v1/v2 с точными pin текущего global draft. | Новая revision/digest; page config и поля сохранены; чтение не мигрирует. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-002`. |
| TEMPLATE-SHELL-003 | По отдельности отправить stale template revision, shell revision и shell digest; инжектировать competing template CAS write перед миграцией и затем повторить миграцию с новой revision. | Stale/racing запросы конфликтуют, competing revision сохраняется; только явный retry мигрирует последнюю legacy revision. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-003`. |
| TEMPLATE-SHELL-004 | Создать/применить page template при отличающемся global shell. | Меняется только page snapshot; глобальная оболочка не затрагивается. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-004`. |
| TEMPLATE-SHELL-005 | Пропустить required shell revision со значением 0, затем передать явный 0. | Пропуск → 400 без вызова Website; явный 0 принимается с точными pin/ETag. | PASS: `TestPageTemplateShellMigrationHTTPAcceptance/TEMPLATE-SHELL-005`. |
| UI-TEMPLATE-SHELL-001 | Открыть legacy/current templates; мигрировать legacy, выбрать CSS в оболочке, отменить picker и draft, отдельно скопировать оболочку в global draft; проверить 390 px и 1280 px. | Видны preview и exact pins; отмена сохраняет прежний media выбор; unsaved draft подтверждается; глобальный draft сохраняется без публикации; layout не обрезается. | PASS на Admin из текущего checkout через in-memory API fixtures: migration `1 → 2`, CSS `text/css` selection/cancel, подтверждение discard, global-shell `PUT` с `If-Match: "0"`; публикации не было. Mobile document width `390px`; form/panel `316px` после исправления min-width. Подробности и скриншоты — [template shell v3 evidence](qa/evidence/20261207-template-shell-v3.md). |

Проверки `go test ./...`, `go vet ./...`, `go build ./...` из пяти затронутых
модулей (`engines/website`, `pkg`, `presentation/admin/sites`,
`workers/prerender`, `main`) и те же три команды для `main -tags=full` —
**18/18 PASS**; у пакета `workers/prerender` нет локальных test-файлов.
Admin 342/342 tests в 73/73 файлах, typecheck/build/lint также PASS; команды и
ограничения записаны в evidence и [QA report](../docs/QA_REPORT.md).
Browser API полностью замокан и не считается live HTTP/PostgreSQL acceptance.
Глобальная shell publication fan-out и stale-activation на disposable
PostgreSQL/S3 остаются отдельным незакрытым gate. Свежий `df -h .` от
7 декабря 2026 показывает `13 GiB` free при документированном минимуме `14
GiB`; перед integration run capacity нужно проверить повторно. Это не
подтверждает полную готовность системы.

> Core local-storage acceptance below is dated 5 December 2026 and was run from
> checkout `b5da106` on `readiness-20261123`; it does not assert that these checks
> were repeated on the 7 December checkout. The older product-wide results later
> in this file refer to baseline `451df72` and are reusable only for unchanged code.
> Contract: [SPEC-local-storage-target.md](https://github.com/Zubrium/core/blob/v1.1.1/spec/SPEC-local-storage-target.md).

## Feature providers — текущая dev_v2 интеграция

Этот follow-up имеет отдельный знаменатель **10 независимых input/result
сценариев, 10/10 PASS**: девять provider-сценариев на контрактном, snapshot,
worker-plan, runtime-host и Admin уровнях плюс проверка совместимости provider
lock с общей shell на объединённом `dev_v2`. Отдельный production E2E прошёл
**1/1 сценарий на 2 страницах и 2 Lighthouse routes** в disposable Compose с
mTLS executor. Результаты и ограничения: [provider evidence](qa/evidence/20261207-feature-providers.md)
и [Compose/browser evidence](qa/evidence/20261208-feature-provider-compose.md).

| ID | Вход | Ожидаемый результат | Фактический результат |
| --- | --- | --- | --- |
| PROVIDER-MANIFEST-001 | Принять v2 placement manifest и v3 placement/provider ZIP; подать неверный kind, экспорт, origin или dependency. | V2 однозначно остаётся page feature; v3 provider имеет ноль slots и не становится placement; неверные контракты и ZIP отклоняются до импорта. | PASS: `TestManifestV2RemainsExplicitlyPlacementOnly`, `TestManifestV3ProviderAndConsumerContracts`, `TestManifestV3RejectsInvalidProviderAndDependencyContracts`, `TestFeatureProviderFixturesAreValidPackages`; все 6 реальных fixture ZIP прошли `PreflightArchive`. |
| PROVIDER-RESOLUTION-001 | Разрешить UI-kit и API provider с транзитивной зависимостью; повторить с циклом, недостающим range, конфликтом, export/API mismatch и изменившимся digest. | Детерминированный exact version/digest/API lock; совместимая родительская запись сохраняется; опасные графы закрываются отказом. | PASS: три `TestDependencyResolver...`; API provider и UI-kit одновременно входят в closure. |
| PROVIDER-SNAPSHOT-001 | Создать snapshot страницы с UI-kit, API provider и транзитивным UI-core; добавить новый build и создать child; отдельно запросить отсутствующий provider. | Один отсортированный lock закрепляет оба типа provider и транзитивный пакет; совместимые версии не сдвигаются; unresolved provider отклоняется до записи child. | PASS: `TestSnapshotLocksProviderClosureAndRetainsCompatibleVersions`, `TestSnapshotRejectsUnresolvedProviderBeforeWritingSnapshot`. |
| PROVIDER-PRERENDER-001 | Передать валидный pinned provider closure и затем по одному нарушить package kind, lock/digest/API/range/export, cycle или наличие пакета. | Render plan принимает только точный транзитивный closure и отвергает неполные/избыточные либо изменённые package inputs. | PASS: `TestValidatePlanAcceptsPinnedProviderClosureAndRejectsInvalidGraph` и `TestValidatePlanRequiresCompletePinnedFeatureAndContentInputs`. |
| PROVIDER-WORKER-001 | Сформировать route render plan с API-provider, объявленным HTTPS origin и consumer placement. | Worker строит content-addressed provider entry, передаёт одинаковый registry в SSR/bootstrap hydration и включает только locked provider origin в CSP. | PASS: `TestPrepareRenderIncludesPinnedProvidersForSSRAndHydration`; production Docker execution отдельно не запускался. |
| PROVIDER-UIKIT-001 | Два разных placement используют один fixture UI-kit: сначала render пустых roots, затем hydrate существующего markup; оба вызывают provider API и dispose. | Provider instance создаётся один раз; каждый placement получает независимый root; SSR markup сохраняется и гидратируется, undeclared exports/API metadata недоступны. | PASS: два lifecycle-host сценария, включая `renders and hydrates both fixture placements through the real shared UI-kit package`; `mountButton`/`hydrateButton` verified on both placements. |
| PROVIDER-API-001 | Два placement consumers вызывают fixture public API provider на разрешённых URL; затем вызывают незаявленный origin. | Одна provider instance обслуживает оба consumers; запросы — HTTPS на exact origin, без credentials, с разрешёнными headers/method; чужой origin не выходит в сеть. | PASS: `uses the fixture public API package from placement hydration without credentials` и `scopes public API provider requests to anonymous HTTPS origins`; 2 allowed mocked calls, denied origin made no third call. |
| PROVIDER-CANCEL-001 | Начать долгий public API request, отменить placement через dispose и разрешить ответ уже завершённому placement. | AbortSignal доходит до fetch; активный запрос отменяется, поздний результат не возвращается и не меняет DOM. | PASS: `forwards a placement AbortSignal to public API calls and aborts on disposal` и `does not return a late provider result after its placement was disposed`. |
| PROVIDER-ADMIN-001 | Декодировать manifest v2/v3 и передать placement selector набор page feature + provider build. | Admin сохраняет типизированный API/dependency metadata, показывает роль provider в registry, а page selector предлагает только page placements. | PASS: `decodes v3 placement dependencies and provider packages while rejecting invalid runtime metadata`, `keeps provider libraries out of the page placement selector`; full Admin typecheck/test/build/ESLint passed. |
| PROVIDER-SHELL-001 | Собрать render plan, где одновременно заданы shell revision/digest/tree и placement с exact UI-kit dependency lock; отдельно подать испорченный provider closure. | Plan сохраняет все shell pins и принимает только корректный provider closure; изменённая зависимость отклоняется без потери shell-контракта. | PASS на объединённом `dev_v2`: `TestPlanWirePinsDocumentShellRevisionDigestAndTree`, `TestValidatePlanAcceptsPinnedProviderClosureAndRejectsInvalidGraph`; текущие test/vet/build для пяти затронутых модулей и `main -tags=full` прошли 18/18. |
| E2E-FEATURE-PROVIDER-001 | На свежем full-profile Compose импортировать `qa-ui-kit` и два consumer ZIP; создать две страницы, каждая с primary + secondary placement; назначить каждой странице prefix route и `(route, snapshot, en-US)` publication target. | На обеих страницах snapshot lock содержит ровно один provider вне placements; immutable Router artifact отдаёт документ по path и scoped assets по prefix, отображает обе кнопки с одним provider instance на артефакт, гидратирует без JS `pageerror`, связывает click с правильным placement; Lighthouse thresholds: performance `>=0.80`, accessibility `1.00`, best practices/SEO `>=0.90`. | PASS, **1/1 E2E scenario; 2/2 snapshots/pages; 2/2 Lighthouse routes**. Source commit `3ed67899`; Lighthouse 12.8.2: обе страницы performance/accessibility/SEO `1.00`, best practices `0.96`. Отдельный audit finding: не настроенный `/favicon.ico` отвечает 404 (`errors-in-console`); см. [Compose/browser evidence](qa/evidence/20261208-feature-provider-compose.md). |

Знаменатели разделены: **10/10 unit/contract input/result сценариев** и
**1/1 production E2E сценарий** на двух опубликованных страницах. Это
подтверждает данный provider workflow, но не полноту всей системы.

## Core local-storage acceptance — checkout `b5da106` (5 December 2026)

Знаменатель — **11 независимых input/result сценариев**. `LOCAL-STORE-001`
содержит четыре отдельные конфигурационные подкомбинации. Runtime acceptance
использует новые локальные SQLite файлы либо две свежие PostgreSQL DB из
run-scoped контейнера; S3 взаимодействие для `*_S3` использует изолированный
protocol mock. Точный preflight и cleanup записываются в [evidence](qa/evidence/20261205-core-local-storage.md).

| ID | Вход | Ожидаемый результат | Фактический результат |
| --- | --- | --- | --- |
| LOCAL-STORE-001 | Resolver получает явные `postgres|sqlite` × `s3|fs`: четыре независимых комбинации. | Каждая конфигурация разрешается с правильными типами, без чужих полей и неявного выбора. | PASS 4/4 subcases: `TestLoadAndResolveAllIndependentStorageCombinations`. |
| LOCAL-STORE-002 | Свежий SQLite+FS Runtime; bootstrap, credential-bound session, file/idempotent replay/revision CAS, FileSet, range read и staging; второй Runtime пробует те же local paths; затем clean restart. | Второй процесс отклоняется; авторизация и immutable bytes/session/FileSet/staging переживают restart; диапазон и cleanup совпадают. | PASS: `TestSQLiteFilesystemRuntimeAcceptanceSurvivesRestart`. |
| LOCAL-STORE-003 | Свежий SQLite+S3 Runtime с S3 protocol mock; создать файл/session, повторно открыть ту же БД вторым Runtime и выполнить restart/read. | SQLite lock блокирует второй Runtime, а файл и credential-bound session сохраняются после restart через S3 adapter. | PASS: `TestSQLiteS3RuntimeAcceptanceSurvivesRestart`. |
| LOCAL-STORE-004 | Новая PostgreSQL DB `zubrium_core_qa_local_storage_20261205r01_pgfs`, отдельные migration/runtime users, FS bytes; второй Runtime с той же FS path и clean restart. | Core мигрирует пустую DB, второй процесс отклоняется по FS lock, файл/session читаются после restart. | PASS; свежий disposable run `core-local-storage-20261205-r01`, `TestPostgresFilesystemRuntimeAcceptanceSurvivesRestart`. |
| LOCAL-STORE-005 | Новая отдельная PostgreSQL DB `zubrium_core_qa_local_storage_20261205r01_pgs3`, миграционный/runtime/admin users и встроенный изолированный S3 mock; полный Core v2 file/group/set/cache flow и listener reconnect. | Авторизация, grants, files, sets, staging, cache invalidation/reconnect и S3 object roundtrip завершаются на свежей схеме. | PASS; тот же disposable run, `TestDisposableCoreV2FileGroupSetAndCacheAcceptance`. |
| LOCAL-STORE-006 | Открыть empty SQLite DB, повторно открыть после migration, затем подать unmanaged tables/schema drift/unsupported version or checksum и `OpenExisting` на пустом файле. | Одна корректная versioned schema создаётся атомарно; конкурентный opener, unmanaged schema, fingerprint drift и неизвестная migration history завершаются ошибкой без adoption. | PASS; `core/infrastructure/sqlite` migration/open/drift tests. |
| LOCAL-STORE-007 | Пропустить ID, JSON/JSON containment, timestamp, arrays, substring search, identity/session and engine-data repository calls через SQLite SQL adapter. | PostgreSQL repository contract сохраняет typed values, revisions, lookup, JSON/time/search semantics и SQL error behavior. | PASS; `core/infrastructure/sqlite` dialect/pool/identity/engine-data acceptance tests, включая `TestSQLiteSubstringSearchPreservesColumnAndArgumentExpressions`. |
| LOCAL-STORE-008 | SQLite Coordinator: повтор idempotent Start, 8 одновременных claimers, complete, close/reopen, read durable result и prune; дополнительно запустить worker через public Runtime. | Ровно одна задача claim-ится, fencing/revision/result сохраняются, workflow завершается и pruning удаляет только просроченную запись. | PASS; `TestSQLiteCoordinatorLeaseClaimCompleteRecoveryAcceptance` и `TestSQLiteFilesystemRuntimeCoordinatorAcceptance`. |
| LOCAL-STORE-009 | FS Put/read/range/delete, короткий/длинный body, повторный key, symlink, traversal, cancellation и interrupted-upload recovery. | Нет частичной публикации/перезаписи/path escape; диапазон точный; удаляются только recovery-owned partial files. | PASS; `core/infrastructure/objectstore` FS acceptance tests. |
| LOCAL-STORE-010 | Вызвать CLI backup/restore на закрытой SQLite DB; повторить backup при занятой FS lock; затем открыть восстановленную БД и попробовать overwrite. | Активное local storage блокирует операцию; backup атомарен и приватен; restore сохраняет запись, проверяет image и отказывается перезаписывать DB. | PASS; `TestSQLiteOfflineBackupAndRestoreCommands` и `core/infrastructure/sqlite/offline_test.go`. |
| LOCAL-STORE-011 | Взять второй lock на SQLite/FS path и проверить runtime startup/close; отклонить противоречивый config; проверить rollback после caller deadline; переполнить invalidation buffer. | Один процесс владеет каждым локальным ресурсом; lock освобождается штатно; rollback снимает write lock и не публикует событие; overflow требует full clear; недопустимые backend комбинации не стартуют. | PASS; `localstorage` lock tests, SQLite rollback/invalidation tests, runtime/config acceptance. |

Result: **11/11 scenario groups PASS**, including all four storage combinations. Для
S3 заявляется protocol acceptance через test server, не проверка внешнего S3
провайдера. Новые resource cleanup result и финальные module commands отражены
в evidence и QA report; они учитываются отдельно от прежних 187 MVP baseline
пунктов.

## Ранее принятый продуктовый scope

Проверяемая ветка `readiness-20261123`, baseline checkout `451df724ec16df569d906150cd93fceb97e2b94d`. Product baseline `c10491c` и его DB-backed acceptance повторно используются только для неизменённого кода; Go/Admin команды повторены в r260, Core CI на SHA `451df72` прошёл, изменённый Router smoke прошёл свежий Compose browser run r259. Go checks — 66/66 команд, Admin — 4/4, Website integration r252 — 6/6 fixtures, browser/E2E r251 — 32/32 уникальных IDs, дополнительно WEB-038, LOADER-005, CACHE-009 и FORMS-LIVE-010. Observability contract r227 — 10/10. Functional union — 186/186; обязательный Compose deployment gate также PASS 1/1; всего 187/187 пунктов именно на этом baseline. [QA report](../docs/QA_REPORT.md), [r260 Go summary](../output/e2e/r260-final-20261205-164106/summary.tsv), [r260 Admin summary](../output/e2e/r260-final-20261205-164106/admin-summary.tsv), [r251 Playwright](../output/e2e/r251-e2e-20261205/playwright.log), [r252 integration](../output/e2e/r249-live-20261205/r252-website-red-integration.log), [Compose r259 evidence](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt).

Full-profile Compose deployment — отдельный обязательный gate **1/1 PASS** в свежем hosted Ubuntu 22.04 run `47542283641`. Конфигурация и full profile запустились с isolated PostgreSQL/Moto/Collector/OpenObserve и mTLS sandbox executor; health/readiness — 204, staging path и права совпали, публичный Router listener ровно один, path-only browser scenario прошёл 1/1. Точный preflight inventory и cleanup приведены в [r259 evidence](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt) и [cleanup verification](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt). Ранее неуспешные r253/r254/r258 сохранены как диагностика, но не засчитываются в знаменатель PASS.

| Ledger / область | Знаменатель | Текущий PASS | Остаток |
| --- | ---: | ---: | --- |
| Tracked machine scenario IDs | 149 | 149 | — |
| Browser/E2E unique IDs | 32 | 32 | Пересекаются с machine ledger; r251 |
| UI policy | 13 | 13 | — |
| Coordinator CC | 31 | 31 | — |
| Core cache | 9 | 9 | — |
| Router cache | 6 | 6 | — |
| Cache, оба слоя | 15 | 15 | — |
| Content formal ledger | 5 | 5 | Не включает workspace/API extensions |
| Content workspace | 13 | 13 | [Current evidence](qa/evidence/20261205-content-workspace-current.md) |
| Additional Content dispatch-recovery input | 1 | 1 | r237 retry after dispatch failure; CONTENT-006 short-key replay is already in tracked IDs |
| Forms | 15 | 15 | — |
| Loader | 5 | 5 | — |
| Observability | 10 | 10 | Deployment gate оценивается отдельно |
| Router path + CAS | 7 | 7 | — |
| Legacy Router cleanup | 1 | 1 | ROUTER-DISP-005 на disposable PostgreSQL/MinIO |
| Worker operational checks | 9 | 9 | Archive 3/3, Media 3/3, Prerender 3/3; [evidence](qa/evidence/20261205-r248-prerender-operational.md) |
| Declared functional scenario scope | 186 | 186 | PASS evidence есть для каждого объявленного input/result scenario |
| Full-profile Compose deployment gate | 1 | 1 | PASS r259: config, startup, health/readiness, sandbox preflight, one public listener, path-only browser smoke и exact cleanup. [Status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt), [preflight](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [cleanup](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt) |

Объявленный MVP acceptance scope закрыт: 186/186 функциональных сценариев и 1/1 обязательный deployment gate, итого **187/187 PASS**. OBS-001..010 остаются отдельным пройденным знаменателем. Это завершение только указанного scope, не statement coverage и не доказательство для будущих требований.

Команды, module readiness, cleanup verification и ограничения описаны в [QA report](../docs/QA_REPORT.md). Точные источники для исходных machine IDs — [scenario reconciliation](qa/evidence/20261204-r231-scenario-reconciliation.json); CONTENT-006 — [r241 evidence](qa/evidence/20261205-r241-content-shortkey.md); Router cleanup — [r232 evidence](qa/evidence/20261205-r232-router-disp-005.md). Raw logs/reports живут в ignored `output/`; они намеренно не коммитятся.

## Целевой Website/Content контракт

Pages имеют server-generated UUID и независимые snapshot trees в пределах `page_id`; snapshots и pages не содержат URL или route. System-wide model и Content records/publication общие для страниц, но разделены по locale: переводы — отдельные records с отдельными IDs и общей translation identity, а публикации и selections изолированы по locale. Публикация запускает durable rebuild fan-out по связанным `(route, locale)` targets; каждый Router target активируется отдельным CAS. При частичном отказе неуспешный target сохраняет прежнюю выдачу, успешные не откатываются, stale results отбрасываются, повторная попытка безопасна.

## Карта вызовов Website

```mermaid
flowchart LR
    Admin[Admin SPA] -->|cookie, CSRF, HTTP| Sites[Admin Sites adapter]
    Sites -->|typed operations| Bus[process-local DataBus]
    Bus --> Website[Website application]
    Website -->|scoped capabilities| Bus
    Bus --> Core[Core: PostgreSQL, S3, cache]
    Website -->|durable task| Coordinator[Core Coordinator]
    Coordinator --> Bridge[Website projection task → Content projection task]
    Bridge --> Bus
    Coordinator --> Workers[Archive / Media / Prerender]
    Workers -->|scoped streams and records| Bus
    Coordinator -->|publication and CAS| Router[Router]
    Visitor[Public client] -->|one listener| Router
    Router -->|configured artifact and file capabilities| Bus
```

Admin-чтение требует Website group level 1, изменение — level 2. Операции темы требуют level 2. Router выдаёт только явно настроенный target. Координатор хранит durable состояние и запускает зарегистрированные задачи; DataBus ограничивает caller и набор операций. Ресурсы PostgreSQL и S3 предоставляются Core.

Для Website фиксируются следующие независимые группы приёмки. Детальные input/result сценарии и зависимости находятся в соответствующих разделах этой матрицы и ledger-файлах. Число сценариев — размер соответствующего набора, включая незапущенные и заблокированные.

| Область | Сценарии и доказательство | Отказы и состояние |
| --- | --- | --- |
| Деревья и retirement | WEB-001..011, WEB-022, WEB-040..041; Website tests and disposable PostgreSQL/S3. | Current machine ledger 42/42 PASS; WEB-022 and WEB-040/041 also passed in r226 disposable PostgreSQL/S3. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| Feature import и runtime | WEB-012, WEB-023..030; Archive, Website runtime and feature ZIP. | WEB-012 and all registered Website integration fixtures passed again in r248; WEB-030 hydration passed in r229. Worker lifecycle acceptance is measured separately as 9/9 operational checks. [Current integration](../output/e2e/r248-prerender-ops-20261205/website-red-integration.log), [Playwright](../output/e2e/mvp-20261204-r229/playwright.log), [r243 Archive evidence](qa/evidence/20261205-r243-worker-operational.md), [r245 Media evidence](qa/evidence/20261205-r245-media-recovery.md), [r248 Prerender evidence](qa/evidence/20261205-r248-prerender-operational.md). |
| Content и fan-out | CONTENT-WORKSPACE, CONTENT-005/006, WEB-021, WEB-031..033; locale publication, durable workflow and PostgreSQL. | CONTENT-005 passed in r229; CONTENT-006 passed live in r241; WEB-021 and WEB-031..033 passed in r226. Formal ledger 5/5; workspace 13/13; dispatch recovery 1/1. [Current evidence](qa/evidence/20261205-content-workspace-current.md). |
| Дизайн | DESIGN-001..009; HTTP, unit and browser tests. | r229 confirms the earlier theme/media/runtime flow, not the current Admin token-editor UI. Current checkout: feature-owned legacy cleanup tests pass 3/3; refreshed E2E-DESIGN-001 is not yet run. [Historical Playwright](../output/e2e/mvp-20261204-r229/playwright.log). |
| Media | WEB-017, WEB-019, WEB-034, WEB-035 and E2E-MEDIA-001; feature profile, Loader, Media worker, JSON Pointer and Admin browser. | WEB-019 passed in r245 after the explicit resource-limit and recovery scenarios; E2E-MEDIA-001 passed in r229; linked functional flows 4/4. Media worker operational checks: 3/3 after live resource-bound, frame/stream, output-size/concurrency, cancellation/restart/idempotency and cleanup checks. [Current integration](../output/e2e/r245-media-recovery-20261205/website-red-integration.log), [Playwright](../output/e2e/mvp-20261204-r229/playwright.log), [r244/r245 worker evidence](qa/evidence/20261205-r244-worker-bounds.md). |
| Prerender и Router | WEB-020, WEB-030..033, ROUTER-DISP-001..006 and Router ledger; disposable PostgreSQL/S3 and browser via test proxy. | WEB-020..033/CAS passed in r226; WEB-030/038, E2E-PUB-001 and E2E-ROUTER-PATH-003..006 passed in r229. CACHE-009 passed via nginx in r229; ROUTER-DISP-005 legacy cleanup passed in r232. |
| Независимость от домена | ROUTER-PATH-001..006; six path-only scenarios. Domains and public CORS belong to proxy; Admin cookie writes retain exact Origin and CSRF. | 6/6 confirmed by current r226/r229 evidence, including E2E-ROUTER-PATH-003..006. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log). |
| Durable Router target CAS recovery | ROUTER-CAS-001; commit locale CAS with lost acknowledgement, competing target CAS, repository reconstruction and replay. | PASS r226 on disposable PostgreSQL; [integration report](../output/test-report-mvp-20261204-r226-integration.json). |

| Сценарий | Вход | Ожидаемый результат |
| --- | --- | --- |
| ROUTER-PATH-001 | Один активный path, запросы через два host и с различными forwarded headers. | Одинаковые route ID, target и результат; host не входит в route cache key. |
| ROUTER-PATH-002 | Создать два route с одинаковым каноническим path. | Второй запрос получает конфликт независимо от предполагаемого домена; конкурентные записи дают не более одного успеха. |
| ROUTER-PATH-003 | На disposable PostgreSQL создать path-only routes и route idempotency receipts; получить preview, изменить набор после preview, затем повторить с новым token и точной фразой. | PASS r229 via E2E-ROUTER-PATH-003. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| ROUTER-PATH-004 | Повторить один upload через разные host с одним idempotency key и одинаковыми данными. | PASS r229 via E2E-ROUTER-PATH-004. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| ROUTER-PATH-005 | В Forms editor указать относительный base path, опубликовать форму и открыть созданные маршруты в Router UI. | PASS r229 via E2E-ROUTER-PATH-005. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| ROUTER-PATH-006 | State-changing Admin запросы с cookie: разрешённые Origin + CSRF и запрещённые Origin или отсутствующий CSRF. | PASS r229 via E2E-ROUTER-PATH-006. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| ROUTER-CAS-001 | На disposable PostgreSQL commit первого locale CAS, удержать его storage acknowledgement, применить конкурирующий target CAS, вернуть потерянный ответ, пересоздать repository и повторить исходный запрос с исходными revisions/idempotency key. | PASS r226 on disposable PostgreSQL. [Integration report](../output/test-report-mvp-20261204-r226-integration.json). |
| Coordinator и workers | Coordinator ledger и worker ledgers; изолированный PostgreSQL, S3 и контейнерные supervisor. | Concurrent Start, LISTEN/reconnect, epoch/fencing, lost acknowledgement, retries, cleanup и shutdown. |

## Сценарии

| Модуль                               | Сценарии, которые должны быть исполняемо проверены                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| ------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Runtime bus и component boundaries   | Для каждого выбранного build profile проверить полноту статического operation allowlist, unique ID/version registration, общий JSON envelope, typed owner mapping, malformed/duplicate/unknown/oversize payload rejection, запрет клиентского выбора operation, сохранение доверенного caller scope, cancellation/deadline и закрытие admission с ожиданием активных вызовов. Stream capability проверяет scope, лимиты, backpressure, cancellation и close ownership без JSON-буферизации. AST/boundary tests доказывают отсутствие прямых runtime-ссылок между компонентами; HTTP ingress сохраняет исходные маршруты и не принимает bus envelope. Coordinator durable guarantees проверяются отдельно от синхронного bus.                                                                                                                                                                                                                                                                     |
| Core Domain                          | Валидированные значения, типизированные ошибки и repository ports; домен не содержит application policies или infrastructure adapters.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| Core public facade и границы модулей | Engines, workers и Presentation импортируют только независимый `pkg/contracts` и используют Core исключительно через scoped DataBus operations; `main` — единственный владелец adapters к `core/presentation`. Для `core.access.authenticate`, `core.access.authenticate-session` и `core.access.require-group` проверить static allowlist, fixed caller module identity, principal response без session internals и отказ до Core-вызова при запросе группы, не объявленной descriptor’ом вызывающего модуля. Core не импортирует и не содержит типов/registry, различающих engines и workers; Coordinator исполняет opaque operation/task-class contracts. AST tests запрещают прямые Core imports/runtime calls и обход bus. DDD-пакеты остаются непосредственно под `core/`, без вложенного `internal`. Междвижковые действия идут только через durable Coordinator как независимые operation tasks/worker’ы и не маршрутизируются через bus. Presentation → engine и модуль → Core идут только через bus; прямых вызовов и facade handle’ов нет.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                     |
| Core access/files                    | Прямые уровни `0/1/2`, отдельное управление администраторами, last-manager protection, metadata CAS, неизменяемые bytes, multi-group read, отзыв доступа, FileSet membership без доступа, fail-closed при ошибках Core.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| Core PostgreSQL/S3                   | Fresh Atlas baseline, DML-only runtime grants, отказ на несовместимой схеме без её изменения, конкурентный bootstrap, rollback, upload recovery, private S3 objects, staging cleanup и cache invalidation между экземплярами. Только disposable ресурсы.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                         |
| Core engine data                     | Namespace/scope isolation, payload/index bounds, selectors, pagination, CAS/ABA, TTL, batch atomicity within one owner namespace including multiple scopes, expiry cleanup и отказ на неизвестной capability.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                               |
| Core Coordinator/workflows           | Main регистрирует только статические generic operation handlers; Core хранит opaque operation/version/task-class contracts и не содержит `WorkerCatalog`, `WorkerRef`, `WorkerHandler`, component registries или engine/worker kinds. Workflow root — generic operation task; class-scoped claims изолируют независимые пулы. Проверить control join без handler/lease, barriers, sibling emission refs, DAG cycle rejection, atomic child commit, регистрацию/readiness, fingerprint/epoch, конкурентный idempotent start, delayed work, restart/result recovery, lease takeover/fencing, retry, terminal failure, cancellation, deadlines, retention и fail-closed store outages.                                                                                                                                                                                                                                                                                                                                                                                                                   |
| Admin identity/Coordinator APIs      | Групповые уровни на каждом запросе, strict query/body validation, безопасные cursors, workflow list/detail с task graph, retry только failed operation-task, приватность payload/results/errors, cookie/Bearer ambiguity, CSRF/exact Origin и no-store.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             |
| Admin worker launch                  | Archive import, Media derivative и Prerender запускаются только typed domain actions; прямой group level 2 на каждый launch/retry, domain authorization и idempotency/conflict. Уровень 1 читает безопасные workflow/task summaries и зависимости; payload/result/diagnostics недоступны. Проверить подтверждённые receipts, список workflows и retry failed Worker-task без возможности retry join-task. Ключ группы `coordinator_jobs` пока сохраняется для уже назначенных grants.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| HTTP Presentation                    | Маршруты `/api/...` без `/vN`, OpenAPI 3.1 parity, строгий bounded JSON decode, единые ошибки, request-size bounds, idempotency/revision headers, session-cookie path и корректная auth transport policy. Проверки охватывают каждый внешний модуль и Admin client.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Admin notifications                  | Profile opt-in, authenticated HEAD probe, SSE headers/heartbeat, exact-Origin/cookie policy, initiator-only process-local events, overflow disconnect, reconnect invalidation, ручной refresh и отсутствие automatic polling. Producers публикуют только доверенные status transitions.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| Loader/File API                      | Resumable multipart upload, checksum/idempotency, restart, per-group authorization, staging recovery, FileSet operations и отсутствие частично видимых файлов; включить disposable PostgreSQL/S3 scenarios.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| Website                              | Системный `ContentModel` по group grant; page UUID/root creation; независимые snapshot trees; шаблоны с CAS и immutable materialization; structural replacement без изменения parent/Content values/Router binding; feature ZIP preflight/import/recovery; typed trusted projections; deterministic artifact validation; rebuild fan-out/retry/stale-result protection и отсутствие partial visible state.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                      |
| Feature runtime (`static-lifecycle`) | WEB-023..029: строгий manifest и отклонение версионированного ABI; чистый ZIP preflight до создания output; immutable dependency lock с version/digest/API version и отказом на циклы и конфликтующие ranges; fail-closed artifact validation; lifecycle `render`/`hydrate`/`update`/`dispose`, cancellation/timeout/dispose и изоляция placements; независимые per-target CAS outcomes и retry только failed; fail-closed supervised executor и встроенный browser host.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        |
| Content                              | Locale workspace/model/records/drafts/history available without any page/snapshot; translated record IDs and unique translation identity per locale/entity; locale catalog revision/default validation; selections/order scoped by stable `(page_id, locale, placement_id, input_key)`; trusted latest-ready page projection used only for selection validation; orphaned selections retained, warned and excluded from runtime; atomic record cleanup across every page selection in locale; one publication atomically captures locale records and all page selections; durable one-per-locale publication intent and idempotent fan-out to affected active `(route, locale)` targets; partial target success preserves each failed target's old artifact and supports retry; no cross-locale fallback; snapshot fork does not initialize or copy Content; clean migration deletes only legacy snapshot-scoped selections and preserves global workspace/history/intents.                                                                                                                                                                                                 |
| Forms                                | Глобальные схемы без snapshot scope: только `key + fields`, глобально уникальный `key`, version/CAS, без миграции старых snapshot-scoped записей. Schema revision and independent `forms_schemas` / `forms_submissions` permission groups; вложенные страницы Admin `/forms`, `/forms/new`, `/forms/:formId` и публикация с редактируемым base path. Submissions фильтруются по обязательному `form_id` и необязательному `key`; принятый `form_key` закреплён в durable session вместе с `submitting`, а session payload v2 явно upcast-ится в v3 без угадывания ключа. Router bindings остаются pinned на версию схемы. Anonymous visitor sessions; upload resume/expiry/cancel; typed field constraints; submit idempotency; immutable accepted submission; CSV filters/escaping/limits/no partial result; deletion with cleanup of all attachments and memberships.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| Router                               | Exact route matching, explicit fallback, GET/HEAD exact file delivery with server-owned `target.disposition` (`inline` only for an allowlisted Core MIME, `attachment` otherwise), strict artifact document/asset delivery, refusal of unknown assets and visitor-selected IDs; registered operations; current Router service grant checks; Loader-backed anonymous upload through scoped stream and Core-owned staging with server-configured MIME/size/idempotency/concurrency limits; Router Presentation never writes files; FileSet only indexes; revocation without file creation; one public listener, one global scope and readiness. `public.content-runtime` is a registered GET/HEAD operation with no visitor input: `enabled`, canonical `page_snapshot_id` and locale come only from server route config; it returns server-selected published content as JSON with `no-store` and a quoted strong `content_revision` ETag; HEAD omits the body, and a matching `If-None-Match` yields 304. Unknown fields, disabled routes, invalid IDs/locales, bodies and query strings are rejected without content disclosure. Locale resolution is valid supported preference cookie → `Accept-Language` quality/order using RFC 4647 Lookup → configured default; unsupported/invalid preference is ignored, wildcard resolves only to default, and locale never comes from path/query. Verify preference endpoint validates same-origin return path and issues host-only cookie with configured lifetime/Secure policy; no content fallback between locales. Verify route locale map/default validation and independent CAS/partial failure/retry. FindMatch пропускает exact-записи, путь которых является префиксом запроса; конфигурация `public.form-upload` использует плоские лимиты/destination и вложенный `form` binding без `snapshot_id`. Прокси deployment не входит в application acceptance; Origin-заголовки `Cache-Control`, ETag и `Vary` и их obedience кэширующим прокси проверяются сценариями `CACHE-007..CACHE-009`. |
| Page retirement                      | Retire page withdraws every registered Router route target durably; route-level partial failure retains the failed target only until retry, while successful withdrawals remain; public delivery no longer exposes retired page after all targets complete. Page identity/snapshots, Content drafts/publications/history, Forms schemas/submissions/attachments and Core files remain; file cleanup requires a separate operation. Retry is idempotent and preserves audit/history.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |
| Archive Worker                       | Повреждённые ZIP, traversal включая Windows paths, symlinks, duplicate paths, count/size/ratio limits, digest, atomic Core output, retries, CAS и cleanup.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| Media/Prerender Workers              | Media: exact manifest-pinned `x-media` profile and processor version, source/profile fingerprint and idempotency; original retained; every immutable derivative inherits groups and joins the same FileSet; editor commits new field value only after all outputs are verified ready; processing failure/cancellation leaves old value intact; invalid source/profile, quota/timeout/restart/retry, checksum/MIME/size and OS-enforced process/resource/network limits. Prerender: strict `render-plan/v6`, locale/route-bound full trusted input digest (snapshot/system-model/content publication revisions, locale catalog revision, selections, feature/runtime pins and exact global shell revision/digest/assets), validation/readiness/error, no-network shell-free sandbox, resource limits, cancellation/restart, Core-only writes, stale-result rejection and prior artifact preservation. Worker outputs are not partially visible; publication independently CAS-activates each `(route, locale)` target with per-target state and retry. Worker tasks call engines only through typed DataBus operations; engines never call each other. |
| Admin UI/Public runtime              | Group-based controls, loading/error/empty states, destructive confirmations, unsaved-change protection, responsive/keyboard behavior и actual public HTML. Feature requests ограничены manifest-declared HTTPS origins and typed contracts; нет секретов в public context; request cancellation/disposal, CSP/CORS и prerender network restrictions проверены. Site editor сохраняет route-аргумент только как relative path до отправки snapshot; устаревшая привязка даёт предупреждение без блокировки. Router route UI и Forms publication не запрашивают domain; одинаковые paths имеют общий namespace и collision feedback. Вложенные страницы `/admin/forms/new` и `/admin/forms/:formId` и публикация с редактируемым base path `/forms/<key>` проверены на всех состояниях загрузки/ошибки. Domain/canonical metadata и public CORS настраиваются внешним proxy; Admin cookie API сохраняет точные Origin и CSRF checks.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |

## Website Design System v2

Знаменатель — девять независимых сценариев. Сбои или незапущенные сценарии остаются в знаменателе.

| Сценарий | Вход и ожидаемый результат | Проверка |
| --- | --- | --- |
| DESIGN-001 | Manifest с валидным typed default принимается. Неизвестные поля, CSS-выражения, ссылки и повторяющиеся ключи отклоняются до записи Archive. | `TestManifestAcceptsOnlyStructuredDesignTokenDefaults`, `TestHandlerValidatesDesignTokensBeforeWritingArchive`. |
| DESIGN-002 | Пустая тема возвращает обязательные коллекции. `legacyFeatureValues`, конфликт имён и коллизия CSS-имени отклоняются. | `TestThemeRejectsLegacyAndNameCollisions`, `TestSnapshotDesignHTTPContract`. |
| DESIGN-003 | Исторический v2 feature value ссылается на base token того же вида и учитывает его responsive overrides при сборке старого snapshot. Новые значения редактора хранятся как literals объявленных feature tokens. | `TestThemeCSSReferencesAndBreakpointOrder`. |
| DESIGN-004 | Структурное сохранение наследует текущий дизайн; удалённый или несовместимый feature override выпадает из темы потомка и её порогов. Исторический base-token payload и родитель не переписываются. | `TestSnapshotChildPersistsDesignAndInheritsItOnStructuralSave`, `TestReconcileRetainsOnlyCompatibleOverrides`. |
| DESIGN-005 | GET возвращает ETag. POST с правом записи и совпадающей ревизией создаёт потомка. Отказ в доступе или валидации не запускает fork. Повтор с тем же ключом сохраняет ID потомка. | `TestSnapshotDesignHTTPContract`, `E2E-DESIGN-002`. |
| DESIGN-006 | На проверенном Admin target отображаются только pinned feature definitions; общих controls для создания групп/base tokens и ссылок между токенами нет. Оператор меняет объявленное значение, отменяет уход и видит сохранённый локальный ввод; страница помещается на 7 ширинах в обеих схемах. | `E2E-DESIGN-001`. |
| DESIGN-007 | Loader загружает PNG. API отклоняет его в роли WOFF2 и принимает в роли логотипа. Авторизованный Admin видит изображение после fork. | `E2E-DESIGN-002`. |
| DESIGN-008 | Реальный feature ZIP, WOFF2 и PNG проходят production publication → verified artifact packaging → Router CAS. Браузер загружает CSS, проверяет 20px/32px breakpoint values и font load, видит accent и logo в feature context; sibling route не раздаёт ресурсы. | PASS r229: published v2 theme, WOFF2 font and logo served from path-scoped artifacts. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log). |
| DESIGN-009 | Legacy v2 theme с base links, responsive base override и orphan key подготавливается как feature-only draft: effective значения становятся literals в нужных breakpoints; группы/base tokens/baseValues удаляются, fonts/logo остаются, исходный объект не меняется. | PASS: `pnpm exec vitest run --config vite.config.ts ../../tests/frontend/admin/src/domains/design-system/types.test.ts` — 3/3 tests, current checkout. |
| BUILD-RECOVERY-001 | Coordinator принимает start сборки, ответ теряется; клиент повторяет POST с исходным idempotency key. | WEB-038 production restart recovery прошёл в r198; см. сценарий ниже. BUILD-RECOVERY-001 остаётся отдельной формулировкой про повтор start POST и не получает PASS от WEB-038. |
| WEB-020 | Актуальный snapshot с immutable feature и закреплённой locale projection; Chromium строит route-specific artifact с hydration, immutable Core files, lost Coordinator acknowledgement, повтором child и stale digest. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-030 | Готовый реальный ZIP с ESM entry, runtime styles, двумя placements и manifest `static-lifecycle`; собрать документ и открыть его в браузере с отключённым, затем включённым JavaScript. | PASS r229 hydratable real feature ZIP in browser. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log). |
| WEB-031 | Две Content publication revisions с selection/media, theme v2, WOFF2 и PNG; изменить draft после второй публикации и собрать обе pinned revisions на одном snapshot. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-032 | В disposable PostgreSQL/S3 запустить prerender и Router CAS; внести cancellation, timeout, worker restart, stale revision и отказ проверки одного asset. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-033 | Один page snapshot и locale назначены двум Router routes с разными paths; выполнить production build для каждого, затем изменить path одного route во время первого build. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-034 | Durable media job уже записан, Coordinator принимает Start по тому же idempotency key, но ответ теряется; следующий GET повторяет Start с полями из записи. | PASS на текущем static acceptance run; [machine report](../output/test-report.json). |
| WEB-035 | Media `dataInput` key и field path содержат `/` и `~`; передать RFC 6901 escaped pointer, проверить pinned profile resolution и Admin path derivation. | PASS на текущем static acceptance run; [machine report](../output/test-report.json). |
| WEB-036 | Два queued build находятся на разных страницах (`MaxPageSize=1`); после рестарта недоступны изменяемые input resolvers. | PASS на текущем static acceptance run; [machine report](../output/test-report.json). |
| WEB-037 | Очередь содержит job для отсутствующего snapshot, snapshot не в `ready` или с другой revision. | PASS на текущем static acceptance run; [machine report](../output/test-report.json). |
| WEB-038 | Disposable full-profile product restart с реальным Core Coordinator: recovery после записи plan до Start и после принятого Start с потерянным подтверждением. | PASS r229 production build recovered through two full-profile process restarts. [Recovery runner](../output/e2e/mvp-20261204-r229/website-build-recovery-runner.log). |
| WEB-039 | Отменить recovery, затем вызвать Coordinator с временной ошибкой, восстановить его и повторить запуск. | PASS на текущем static acceptance run; [machine report](../output/test-report.json). |
| WEB-040 | На disposable PostgreSQL/S3 удержать первый retire request после miss receipt; второй запрос с тем же page ID, If-Match и idempotency key фиксирует receipt+tombstone и запускает workflow. Освободить первый запрос, пока Router withdrawal удерживается. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-041 | На disposable PostgreSQL удержать первый retire preparation после miss receipt. Второй запрос с тем же page ID/If-Match, но другим idempotency key, фиксирует transaction; первый затем продолжает. | PASS r226 on current disposable PostgreSQL/S3 integration run. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| WEB-042 | Coordinator root и derivative child уже succeeded, но workflow остаётся running, ожидая media finalizer; bus передаёт nil aggregate result как raw `null`, Core выдаёт глобальные несмежные revisions. Прочитать job, пока финализатор опрашивает её. | PASS r226 current integration report. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| BUILD-WORKFLOW-UNIT | Build workflow authorization, pinned plan/idempotency, отказ/повтор Start, CAS и проверка root/child/manifest. | Fresh application acceptance с test doubles включает WEB-036/037/039; production restart/recovery прошёл в WEB-038 r198. Отдельная operational acceptance workers остаётся открытой ниже. |

## Website global document shell — current checkout

Знаменатель — **9 независимых input/result сценариев**. Shell-specific
приёмка отделена от исторического product baseline и от общего Website ledger;
статус каждого сценария подтверждён соответствующим evidence ниже.

| Сценарий | Вход и ожидаемый результат | Фактический результат |
| --- | --- | --- |
| SITE-SHELL-001 | Безопасное typed дерево head/body с SEO, одним `<main>`, двумя placement markers, escaping и допустимым verified asset рендерится с сохранённым порядком, SRI и route-scoped path; вредная разметка отклоняется до вывода. | PASS: `pkg/render` tests `TestRenderPageUsesVisualShellAndPreservesOrderedHeadNodes`, `TestRenderPageRequiresVerifiedShellAssetAndUsesRouteScopedPath`, `TestRenderPageRejectsInvalidShellBeforeWritingOutput`; package test/vet/build прошли. |
| SITE-SHELL-002 | Стандартная оболочка начинается с явной revision 0; валидное сохранение создаёт draft revision, повтор idempotency key не пишет новые записи, stale CAS и invalid tree ничего не меняют. | PASS: Website application tests `TestDocumentShellStartsAtExplicitRevisionZeroAndSaveCreatesDraftOnly`, `TestDocumentShellSaveIsCASProtectedAndIdempotent`, `TestDocumentShellPublishPinsDraftWithCASAndIsIdempotent`, `TestInvalidDocumentShellDoesNotWriteCoreRecords`; package test/vet/build прошли. |
| SITE-SHELL-003 | Без сессии GET отклоняется; авторизованный GET возвращает ETag; invalid payload не вызывает запись; корректный save требует revision/key; publish, status и retry используют точные revision/digest/run. | PASS: `TestDocumentShellHTTPContractCoversReadSavePublishStatusAndRetry`; `presentation/admin/sites` test/vet/build прошли. |
| SITE-SHELL-004 | Build с pinned shell revision/digest, tree и CSS bytes формирует exact route-scoped CSS mapping с SHA-256/SRI и hydratable feature markup; отсутствие verified file mapping отклоняется. | PASS: `TestPrepareRenderUsesExactDocumentShellTreeAndVerifiedAsset` исполнен через временный Go overlay со всеми семью `tests/go/workers/prerender/*_test.go`; worker suite: 26/27 верхнеуровневых тестов PASS, 1 Docker lifecycle test SKIP без disposable pinned image/executor; overlay `go vet` и модульные test/vet/build прошли. |
| SITE-SHELL-005 | Durable publication сохраняет одну точную revision/digest для настроенных targets; повтор публикации и retry идемпотентны; чужой digest отклоняется. | PASS: `TestDocumentShellPublicationIsStableAndRetryIsPinnedAndIdempotent`; main default и full test/vet/build прошли. Это service-level тест, не live database acceptance. |
| SITE-SHELL-006 | Оператор переставляет head/body keyboard controls, редактирует структуру и preview, отменяет уход без потери локальных изменений, публикует mock partial failure, видит per-route outcomes и повторяет failed run; cookie/CSRF write headers валидны. | PASS в отдельном Playwright context с перехватом API на Admin из текущего checkout. Mock partial failure/retry и unsaved confirmation проверены; live Admin API не вызывался. 390px screenshot сохранён в evidence. |
| SITE-SHELL-007 | CSS picker отменяет изменение без замены прежнего файла; stylesheet/script показывают только совместимые MIME types; после выбора alternate CSS сетевой 503 виден оператору и не теряет прежний ID. | PASS в отдельном Playwright context: CSS cancellation, JS-only filtering, injected 503 error state и `previousSelectionPreserved=true`; browser `pageerror` — 0. Намеренные HTTP 503 отражаются в console/network log. |
| SITE-SHELL-008 | На disposable PostgreSQL/S3 опубликовать shell для нескольких настроенных route/locale targets, принудительно отказать одному build/CAS, повторить только неуспешные цели и проверить сохранение старых artifacts. | PASS: run `site-shell-20261207-d6302134`, full build-tag selector, 3 route targets одной locale; один build и один Router CAS отказали, сохранив старые artifacts; retry завершил только две failed цели и не перестраивал успешную. Использованы disposable PostgreSQL/S3, Core persistence, production Coordinator/task handlers и Router CAS. В build boundary использован детерминированный acceptance workflow вместо Docker/mTLS worker. [Run evidence](qa/evidence/20261207-site-shell-integration.md). |
| SITE-SHELL-009 | После создания route artifact, построенного по shell revision N, но до Router CAS опубликовать N+1; старый activation обязан завершиться `stale_build_input`, сохранив Router artifact и slot revision. | PASS: вложенный `SITE-SHELL-STALE-001` в том же disposable run публикует N+1 между материализацией старого результата и activation; production activation перечитывает pointer и отвергает N, Router artifact и slot revision не меняются. Точный предел теста — без отдельного процесса Docker/mTLS prerender worker. [Run evidence](qa/evidence/20261207-site-shell-integration.md). |

**Current shell score: 9/9 independent scenarios PASS.** Подробные команды,
mock endpoints, disposable resource inventory, cleanup и пределы проверки — в
[shell evidence](qa/evidence/20261207-site-document-shell-publication.md) и
[integration follow-up](qa/evidence/20261207-site-shell-integration.md).

## Forms и Loader через публичный Router

Знаменатель — десять сценариев. `E2E-FORMS-001` выполняет первые шесть на PostgreSQL и MinIO.

| Сценарий | Вход и ожидаемый результат | Статус |
| --- | --- | --- |
| FORMS-LIVE-001 | Создание, изменение и переименование схемы с ревизией предыдущего ответа после других записей в БД. Обе версии продвигаются; устаревший pinned route отклоняет сессию и очищает cookie. | pass |
| FORMS-LIVE-002 | Пустой запрос создаёт приватную сессию, повтор с cookie возвращает её ID. Cookie — host-only, HttpOnly, SameSite=Strict; JSON не содержит token, ответ `no-store`. | pass |
| FORMS-LIVE-003 | Raw PNG под допустимым полем через Router staging и Loader. Повтор ключа возвращает тот же attachment и одну FileSet membership. | pass |
| FORMS-LIVE-004 | Submit с attachment capability возвращает receipt. Повтор того же payload возвращает тот же ID; другой payload конфликтует. Admin читает исходное значение и Core ID вложения. | pass |
| FORMS-LIVE-005 | Экспорт с фильтром по form ID возвращает целый CSV; формулоподобное значение экранируется. | pass |
| FORMS-LIVE-006 | Удаление принятого ответа с If-Match и отмена активной сессии с вложением удаляют только свои файлы и memberships. | pass |
| FORMS-LIVE-007 | Истечение TTL отправленной формы с used/unused attachments; periodic cleanup, запрет stale submission и повторяемая отмена. Активный upload на границе TTL отдельно проверен `FORMS-005`. | PASS r229; current browser/restart input is in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) and dedicated recovery logs. |
| FORMS-LIVE-008 | Границы размера, строк и параллельности CSV. Ошибка без частичного файла. | PASS r229; current browser/restart input is in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) and dedicated recovery logs. |
| FORMS-LIVE-009 | Отзыв grant отдельной Forms file-service identity при активном Router grant и существующих routes. Новые Core files и memberships запрещены. | PASS r229; current browser/restart input is in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) and dedicated recovery logs. |
| FORMS-LIVE-010 | Multipart attachment через Router/Loader; durable `submitting` reservation переживает отказ записи submission, restart и повтор исходного cookie/payload/idempotency key. | PASS r229; current browser/restart input is in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) and dedicated recovery logs. |

Модульный ledger `FORMS-001..011` содержит одиннадцать независимых сценариев. `FORMS-006` задаёт конкурентное переименование ключа после durable `submitting` reservation и проверяет, что submission сохраняет ключ принятой версии схемы. `FORMS-007` проверяет upcast старой global session payload v2 в v3. `FORMS-008` подтверждает fail-closed recovery, если pending v2 submission пережила rename и старый ключ нельзя проверить. `FORMS-009` проверяет compensation на границе Router→Forms→Loader: истечение сессии после Loader commit удаляет точный file revision, повторяет abort и не создаёт FileSet membership. `FORMS-010` подтверждает, что periodic cleanup повторяет удаление после временного сбоя Core, сохраняет used attachment и удаляет истёкшую submitted session. `FORMS-011` проверяет текущий file-service grant до создания upload reservation. Свежий scoped прогон r113: 10/11 execution PASS (`FORMS-001..004`, `006..011`); `FORMS-005` относится к уровню E2E и не входил в этот execution subset. В текущем r198 подтверждены `FORMS-005`, `FORMS-LIVE-007..010` и `LOADER-005`; вместе с текущими static scenarios это закрывает 15/15 Forms ledger inputs. [Playwright](../output/e2e/codex-r198-fullqa/playwright.log), [Loader](../output/e2e/codex-r198-fullqa/loader-resume.log), [Forms restart](../output/e2e/codex-r198-fullqa/forms-live-010.log). См. [r113 report](../output/readiness-current-261202-design-codex-mvp-r102/forms-r113/forms-report-r113.json), [r112 broad report](../output/readiness-current-261202-design-codex-mvp-r102/release-r112.json).

## Content publication trigger

## Независимая рабочая область Content и page selections

| Сценарий | Ожидаемый результат | Evidence и ограничение |
| --- | --- | --- |
| CONTENT-WORKSPACE-001 | Начальная загрузка Content для настроенной locale при отсутствии pages и snapshots. | PASS, current application test; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-002 | Создать, изменить, сохранить и восстановить records/history без выбора страницы. | PASS, current global application test; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-003 | Выбрать страницу и изменить placement selections. | PASS, current application test; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-004 | Новый snapshot той же страницы сохраняет placement/input IDs. | PASS, current stable-page/snapshot application tests; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-005 | Текущая trusted projection больше не содержит сохранённый placement/input. | PASS, Admin возвращает сохранённый выбор как orphan; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-006 | Опубликовать locale с records и selections нескольких страниц. | PASS, текущая multi-page publication application test; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-007 | Конкурирующий page selection save во время locale publication. | PASS, application CAS race с `-race`; один победитель и отсутствие частичного состояния; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-008 | Перезапустить систему с несколькими pending publication intents и потерянным подтверждением; конкурентно доставить следующую publication. | PASS r233 на disposable PostgreSQL/S3; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-011 | Recovery loop после activation, dispatch failure до Start и параллельный replay одного intent. | PASS r237 live activation/failure/retry плюс current composition replay tests; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-012 | Опубликовать locale, для которой нет configured Router target. | PASS r237: pending `fr-FR` intent не подтверждён, durable run отсутствует; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-013 | Активировать publication recovery hook при уже сохранённом pending intent. | PASS r237, full Core/Coordinator activation drain после контролируемого первого отказа; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-009 | Применить чистый переход со snapshot-scoped legacy selections. | PASS r235 на disposable PostgreSQL; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-WORKSPACE-010 | Fork snapshot при Content выключенном или пустом. | PASS, current Website application test; [evidence](qa/evidence/20261205-content-workspace-current.md). |
| CONTENT-005 | Создать feature-backed record с `media` полем, выбрать его по стабильному page/placement ID, опубликовать locale и запросить public content-runtime. | PASS r229; feature-backed publication and private media boundary. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |

| Сценарий | Ожидаемый результат | Evidence и ограничение |
| --- | --- | --- |
| Content publication с допустимым HTTP `Idempotency-Key` длиной 1–15 символов и повтором запроса. | Workflow key детерминированно сохраняет caller key; повтор не создаёт новый run. | PASS r241 на disposable full profile: Admin cookie/CSRF, `Idempotency-Key: x`, replay той же публикации, один revision advance и один успешный durable Coordinator workflow; дубликата после replay нет. [Run evidence](qa/evidence/20261205-r241-content-shortkey.md), [Playwright](../output/e2e/r241-contentshort-20261205/playwright.log), [cleanup](../output/e2e/r241-contentshort-20261205/cleanup-verification.txt). |
| Dispatch не подтвердил запуск после успешного Content commit. | Intent остаётся pending; recovery продолжает с другими intents, затем повторяет тот же idempotency identity. | PASS r237 live Core/PostgreSQL/Coordinator: отказ до Start оставил intent pending и один failed run; retry стартовал тот же durable run и подтвердил intent. [Evidence](qa/evidence/20261205-content-workspace-current.md). |
| Повтор доставки старой locale publication после более новой revision той же locale. | Старый receipt возвращает прежний workflow identity и не подтверждает/не заменяет более новую publication. | PASS r233 current disposable PostgreSQL/S3: persisted revisions, lost acknowledgement, Core restart and concurrent newer publication converged without replacing the old workflow identity. [Evidence](qa/evidence/20261205-content-workspace-current.md). |
| Crash после Content commit до запуска workflow; потерянное подтверждение запуска, параллельное восстановление и более новая publication. | Атомарно сохранённый intent переживает startup; создаётся одна logical task, stale receipt не подтверждает новую revision, Content commit не откатывается. | PASS r233/r237 current disposable PostgreSQL/S3: lost acknowledgement, restart, concurrent next revision and controlled pre-Start failure with same-run recovery. [Evidence](qa/evidence/20261205-content-workspace-current.md). |

## Router с одним публичным listener

| Сценарий | Ожидаемый результат | Статус |
| --- | --- | --- |
| Оператор открывает список и детали маршрута, создаёт маршрут и меняет цель. | HTTP-ответы содержат контрактные поля; сохраняются ID/revision, неизвестные поля отклоняются, Admin показывает revision. | PASS r229: Admin route create/edit, required disposition, path-only request and public delivery were exercised in E2E-ROUTER-006 and route cleanup flows. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log). |
| Запуск продукта на свежей PostgreSQL с единым конфигом Router. | Один публичный listener маршрутизирует только по path; домены и публичная CORS policy принадлежат proxy; неизвестные YAML keys отвергаются. | PASS r229 host-process profile и r259 full Compose profile: ровно один listener, host-independent path delivery, конфиг и startup валидны. [E2E](../output/e2e/mvp-20261204-r229/playwright.log), [Compose status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt). |

## Router replacement of static artifact targets

| ID | Вход | Ожидаемый результат | Проверка |
| --- | --- | --- | --- |
| ROUTER-REPLACE-001 | Заменить target, декодированный из JSON без внутренних locale revisions; затем прочитать, разрешить и активировать locale. | Изменённый slot получает следующую ревизию, новый — 1. Чтение и CAS работают, неизменённые slots сохраняют ревизии. | `TestReplaceTargetPersistsLocaleRevisionsFromWireTarget` |
| ROUTER-REPLACE-002 | Переключить core-file на static artifact и обратно. | Новый locale получает ревизию 1; оба сохранённых состояния читаются. | `TestReplaceTargetInitializesLocaleWhenChangingTargetKind` |

## Router core-file disposition scenarios

Контракт: [SPEC-router-engine](../openspec/specs/router-engine/spec.md) и [router.yaml](../openspec/openapi/router.yaml). `inline` — серверное поле Router target, а не query-параметр посетителя. `/site` не публикует и не хранит этот режим. Статус `pass` выставляется только после реального прогона с командами и результатом в [QA report](../docs/QA_REPORT.md).

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| ROUTER-DISP-001 | Exact `core-file`, явное `inline` и MIME из Core allowlist. | GET возвращает `inline`, MIME Core, `no-store` и исходные байты. | pass (Go и disposable HTTP) |
| ROUTER-DISP-002 | Явное `attachment` для inline-safe MIME. | GET возвращает `attachment` с тем же MIME и телом. | pass (Go) |
| ROUTER-DISP-003 | Небезопасный MIME при явном `inline`. | Router принудительно выставляет `attachment`. | pass (Go) |
| ROUTER-DISP-004 | HEAD и conditional GET для inline-safe файла с явным `inline`. | HEAD → 200 без body; conditional GET → 304 с `inline`. | pass (Go) |
| ROUTER-DISP-005 | Disposable БД содержит legacy и валидные core-file routes; Core restart; cleanup preview, stale inventory, неверное и верное подтверждение. | Startup сохраняет legacy запись; legacy и неактивный route дают 404, валидный receipt route отдаёт исходный файл. Неавторизованный запрос, stale inventory и неверная фраза отклоняются без изменения записей. После подтверждённой очистки inventory исчезает; валидный route пересоздаётся и отдаёт исходный файл. | PASS r232, 1/1. [Run evidence](../tests/qa/evidence/20261205-r232-router-disp-005.md). |
| ROUTER-DISP-006 | Файловый маршрут в Admin Router и `/site`. | Router form требует выбрать режим, запрос и ответ содержат `disposition`. GET отдаёт `inline` и исходные байты; после правки HEAD отдаёт `attachment`. В `/site` нет этого поля. | PASS r229 via E2E-ROUTER-006. [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |

## Изоляция HTTP/OpenAPI API-модулей

Контракты: [`openspec/openapi/`](../openspec/openapi/). Каждый Presentation-модуль владеет своим префиксом; неизвестный Admin-путь не обслуживается соседним адаптером. Статус `pass` выставляется после реального прогона контрактных/роутинговых тестов и изолированного smoke-прогона; команды и результаты фиксируются в [QA report](../docs/QA_REPORT.md).

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| API-ISO-001 | Все 8 OpenAPI-контрактов загружены и проверены AST-тестом против регистраций `ServeMux`. | `operationId` уникальны; каждый путь принадлежит префиксу владельца; нет внешних `$ref`; каждая объявленная операция имеет обработчик и наоборот. | pass |
| API-ISO-002 | Admin mux собран с включёнными Identity/Content/Forms/Notifications, Core не готов. | Identity обслуживает только явные шаблоны; `/api/admin/unknown-module-route` → 404; `/api/admin/content` и `/api/admin/forms` → 404 без `307`; регистрации детерминированно отсортированы. | pass |
| API-ISO-003 | Notifications включён/выключен при наличии Identity и сессий. | Включён: отдельный адаптер на `/api/admin/notifications`, авторизованный SSE с доверенным Origin → 200; выключен: путь → 404. | pass |
| API-ISO-004 | Router process получает публичный и Admin handler раздельно. | Публичный listener возвращает 404 для `/api/admin/router/*` и чужих Admin-путей; Admin handler остаётся доступен только на авторизованном Admin listener. | pass |

## Строгие границы модулей

Контракт зафиксирован в [SPEC-modular-platform.md](../openspec/specs/modular-platform/spec.md). Статусы `pass` выставляются только для сценариев с evidence в [QA report](../docs/QA_REPORT.md).

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| ARCH-001 | AST-проверка всех модулей на прямые cross-module handle’ы и `*core/presentation.Runtime` вне registration в `main`. | Прямых межмодульных вызовов нет; Core вызывается только адаптерами `main` по DataBus. | pass |
| ARCH-002 | Presentation вызывает чужой engine (Forms, Loader, Website, Router, Content). | Вызов идёт только через зарегистрированную DataBus operation; facade handle’ов нет; внешний HTTP-ответ сохраняется. | pass |
| ARCH-003 | Два engine участвуют в одной бизнес-цепочке (например snapshot → pre-render → pre-render with content). | Оркестрация только через Core Coordinator workflow с независимыми task/worker; прямого или bus-вызова engine→engine нет; асинхронность только здесь. | pass |
| ARCH-004 | Публичная загрузка через Router operation. | Тело передаётся scoped stream в Loader по DataBus; Router не использует ФС; байты и checksum владеет Core/Loader staging. | pass |
| ARCH-005 | Dispatch DataBus operation с module ID/class. | Allowlist и module/class проверяются на dispatch/registration; workflow-операции зарегистрированы; клиент не может передать `operation_id`. | pass |
| ARCH-006 | Отдельная сборка Presentation-модулей при `GOWORK=off`, подключены notifications. | Циклов go.mod нет; notifications — отдельный модуль `presentation/admin/base/notification`; публичный Router не зависит от Admin auth; SSE-контракт сохранён. | pass |

## Admin UI browser scenarios

Статусы ниже относятся только к указанным input/result проверкам; подробные команды, evidence и ограничения — в [QA report](../docs/QA_REPORT.md). `pass` не распространяется на незапущенные Content/Feature runtime сценарии.

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
UI-POL-001..013 — отдельный browser acceptance denominator (13 сценариев), не включённый в 147 product ledger. Статусы ниже относятся только к конкретным проверенным input/result сценариям; полные команды, evidence и ограничения — в [QA report](../docs/QA_REPORT.md). Частичная проверка не считается pass.

| UI-POL-001 | Disposable target построен из текущего checkout; `/healthz`/`/readyz` и build identity проверены, рабочие порты свободны. | `verify-target.sh` разрешает записи только в изолированный стек. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-002 | Ключевые Admin-экраны на ширинах `360/390/768/1024/1280/1440/1920 px`, в светлой и тёмной темах. | Нет горизонтального overflow на всех ширинах; mobile targets ≥44 px при 360/390 px. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-003 | `ThemeToggle` переводит system → light → dark → system между экранами. | Body и `theme-color` соответствуют tokens, выбор сохраняется. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-004 | Lighthouse для `/admin/forms`. | Accessibility, Best Practices и SEO равны 1; список failures пуст. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) and [Lighthouse](../output/e2e/mvp-20261204-r229/lighthouse-ui-pol-004.json) |
| UI-POL-005 | Создать форму и отправить невалидный Go RE2 шаблон `[`. | Inline alert локализован; форма не создаётся, введённые значения остаются в редакторе. Router path отдельно проверяется в UI-POL-009. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-006 | Несохранённые изменения в Forms, Content и Site editor; выбрать «Остаться» и «Покинуть страницу». | Ни один путь не теряет данные молча. | PASS on [browser run 612a903](https://github.com/Zubrium/cdn/actions/runs/52582370827); autosave failure isolated in the test. |
| UI-POL-007 | На 390×844 открыть Media, переключить grid/list, выполнить пустой поиск и очистить query, открыть details, дождаться фокуса в поле имени файла и закрыть Escape, открыть upload dialog и закрыть доступной кнопкой. | URL/state синхронизированы; dialogs доступны и закрываются. Mobile targets покрывает UI-POL-002; media picker permissions/cancel/value — E2E-MEDIA-001. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-008 | Site editor: page/snapshot, вкладки «Фичи»/«SEO» и восстановление draft после reload. | Snapshot остаётся тем же; unsaved поля восстанавливаются. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-009 | Router UI: создать и подтвердить точный path `/qa` с Core file target. | Создание и публикация без host/domain поля; disposition обязателен. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-010 | Submissions: изменить `form` и `key` filters. | URL обновляется через replace; список совпадает с фильтрами. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-011 | Content projection недоступен после загрузки locales. | Локализованный unavailable и работающий Retry; данные не изменяются до успешного ответа. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-012 | В Admin открыть access management: создать пользователя, проверить отдельное `can_manage_administrators`, выставить группе уровни 1/2/0 и отозвать credential. | Admin management остаётся разрешённым при Content level 0; Content-запросы запрещены, отозванный credential не создаёт сессию. | PASS r229; exact browser input/result scenario in [Playwright](../output/e2e/mvp-20261204-r229/playwright.log) |
| UI-POL-013 | Admin notifications: открыть авторизованный SSE, оборвать первое соединение, проверить reconnect и отсутствие polling fallback; отдельно отключить профиль и проверить empty state/event refresh. | Enabled stream авторизован, `no-store`, reconnect работает; при disabled profile stream не открывается и polling не включается. | PASS r229+r230: 5/5 subchecks; empty state refreshes after delivered SSE event. [r230](../output/e2e/mvp-20261204-r230-ui013/playwright.log) |

## Observability

Контракт: [SPEC-observability](../openspec/specs/observability/spec.md). OBS-001..010 — исполняемые input/result проверки, а не утверждения о наличии кода. Full-profile Compose deployment — отдельный acceptance gate и не входит в OBS denominator. `pass` выставляется только после реального прогона и записи команды/результата в [QA report](../docs/QA_REPORT.md); `blocked` сохраняет точный prerequisite и не считается пройденным. Denominator OBS-сценариев считается отдельно от Website ledger; statement coverage его не заменяет.

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| OBS-001 | Изолированный стек с включённым observer; `GET /healthz` на Admin listener. | Ответ 204; в `logs.jsonl` (file mode) или потоке логов OpenObserve нет записи `http request completed` для `/healthz`; метрики `zubrium_http_server_requests_total{http_route="/healthz",...}` и `zubrium_http_server_duration_seconds{...}` увеличились; `/metrics` отдаёт Prometheus text format с `no-store`. | pass |
| OBS-002 | Авторизованный `PATCH` статуса формы с несовпадающим `If-Match`/`expectedRevision` в disposable Forms. | HTTP 409; в span `http.server` — `http.status_code=409`, `span.status=error`, `outcome=error`; в логе — level warn/error и тот же `trace_id`; тело запроса, cookie, credential и значения полей формы отсутствуют в атрибутах. | pass |
| OBS-003 | Авторизованный `GET /api/admin/forms?...` с корреляционным заголовком. | Ответ 200 содержит `X-Request-ID` (span_id) и согласованный `X-Trace-ID` (trace_id); по этому `trace_id` находятся запись в логах и span `http.server` с тем же `module.kind=presentation`, `module.id`, `component.id`, `operation.id`; raw query string не попал в `http.route`. | pass |
| OBS-004 | Завершённая worker task disposable стека (например, media derivative), известен Task.ID. | Span `worker.task` и метрики `zubrium_worker_task_total/duration_seconds` несут `module.kind=worker`, фактический `module.id`, `component.id`, `operation.id` и `outcome`; identity не подменяется на `composition` или `bus`. | pass |
| OBS-005 | `observability.mode: file`, каталог наблюдателя доступен, выполнены HTTP- и bus-вызовы. | Созданы `logs.jsonl`, `spans.jsonl`, `metrics.jsonl`; каждая строка — валидный JSON с обязательными атрибутами раздела 3 спецификации; при превышении `max_file_bytes` создаётся `.1` и число файлов не превышает `max_files`. | pass |
| OBS-006 | Disposable Collector/OpenObserve; OTLP Observer sends one trace through an HTTP test handler, dispatcher-compatible bus instrumentation boundary, and worker operation. | OpenObserve search finds logs, traces and metrics with common `trace_id` and required service/profile/module/component/operation markers; Collector debug output contains traces with all three spans and HTTP/bus metrics. | PASS r227 live disposable stack. [Report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| OBS-007 | `GET /api/admin/forms` с невалидным `traceparent` (короткий trace_id, не-hex, нулевой span_id), затем с валидным `traceparent`. | Невалидный заголовок игнорируется: создаётся новый root trace, ответ 200, ошибки трассировки нет; валидный заголовок сохраняет исходный `trace_id` в дочернем span'е. | pass |
| OBS-008 | Full-profile fixture always executes a local file-mode boundary: HTTP middleware → typed task call → worker-task Dispatcher constructor shared with production worker-pool wiring → production worker-observation wrapper. With disposable endpoints configured, it then runs against a closed Collector and live OTLP with a fresh recovery trace ID. | HTTP and task results stay successful; request/shutdown remain bounded; OpenObserve contains `http.server`, `bus.dispatch`, and `worker.task` in one recovery trace. | PASS r227 live disposable stack. [Report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| OBS-009 | Попытка передать в observer атрибуты с ключами `token`, `cookie`, `authorization`, `body`, `form`, `query`, а также PII под безопасным ключом; отдельно — ключи кэша, `file.id`, `principal.id`, `url`, `locale` и `user.agent` из [SPEC-caching.md](../openspec/specs/caching/spec.md). | Сгенерированные записи не содержат эти ключи/значения; строковые значения санитизированы и ограничены по длине; метрические серии остаются низкой кардинальности. | pass |
| OBS-010 | Параллельные HTTP-запросы и bus dispatch с последующим graceful shutdown приложения/компонента. | `trace_id` не смешиваются между запросами; span закрывается один раз; метрики не дублируются после shutdown; `Close` завершается в пределах shutdown timeout и не меняет бизнес-результат. | pass |

## Full-profile deployment acceptance

This gate is mandatory for release and has an independent denominator; it is not part of OBS-001..010 or the 186 functional scenario union.

| ID | Input and expected result | Current status |
| --- | --- | --- |
| DEPLOY-COMPOSE-001 | Start the full product profile from a fresh disposable PostgreSQL/Moto/Collector/OpenObserve Compose project; use a dedicated mTLS executor; make the host staging path, app mount destination, and configured prerender staging path agree; verify sandbox preflight, `/healthz`, readiness, exactly one public Router listener, one path-only route smoke, and exact cleanup. | PASS 1/1 r259. Fresh Ubuntu 22.04 runner had 85.71 GiB free. Config check and product image build passed; host/app/executor use `/var/lib/zubrium`, configured prerender path `/var/lib/zubrium/prerender`, UID:GID 1000:1000 mode 0700; `/healthz=204` with run-specific identity, `/readyz=204`, mTLS sandbox probe passed, one listener, `E2E-ROUTER-006` browser smoke 1/1, cleanup 0 remaining run resources. [Preflight manifest](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [config](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/application-config-check.txt), [health/readiness](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/health-readiness.txt), [sandbox](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/sandbox-docker-probe.txt), [browser smoke](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/path-only-router-browser-smoke.txt), [cleanup](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt). |

## Кэширование

Контракт: [SPEC-caching](../openspec/specs/caching/spec.md). CACHE-001..CACHE-015 — 15 independent input/result scenarios. Текущий current-checkout union: 15/15 PASS; CACHE-009 прошёл через disposable nginx в r229. Исторический r198 результат не используется как замена текущему evidence.

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| CACHE-001 | Изолированный стек с `strict`, обязательные hot keys из inline-конфига и published artifacts; доступны PostgreSQL/S3 и Core/Router profile; цель `authorization` включена только после согласования `access_epoch` в замороженном Core. | Компоненты объявляют Ready только после завершения всех включённых обязательных целей; `/metrics` содержит `zubrium_cache_operations_total{HIT}`, `zubrium_cache_warmup_keys_total{result="WARMED"}` и `zubrium_cache_warmup_duration_seconds`. | pass |
| CACHE-002 | Два прогона: обязательный ключ завершается ошибкой/таймаутом; отдельно — optional ключ завершается ошибкой. | В первом случае компонент не Ready, startup останавливается failure; во втором Ready сохраняется, растёт `zubrium_cache_warmup_keys_total{result="FAILED"}`. | pass |
| CACHE-003 | Конфиг с явными `timeout`, `per_key_timeout`, `concurrency`, `max_keys`, `retry.attempts` и `retry.backoff`; число ключей превышает `max_keys`. | Набор ключей обрезается до `max_keys` детерминированно, параллелизм не превышает `concurrency`, общее время не превышает `timeout`, скрытые значения не подставляются; невалидный конфиг отвергается до старта. | pass |
| CACHE-004 | При включённой цели `authorization` после успешного прогрева отозван grant runtime principal или изменена group/credential, затем выполнен авторизованный Read. | Warmed `core.authorization` признаётся непригодным по `access_epoch`; доступ закрыт либо выполняется полная перепроверка, stale права не используются. | pass |
| CACHE-005 | После прогрева изменён/удалён Core file; отдельно проверен reconnect LISTEN-слушателя инвалидации. | `pg_notify` в той же транзакции инвалидирует точный ключ, reconnect очищает кэш целиком; `core.bytes`/`core.metadata` не отдают stale байты. | pass |
| CACHE-015 | В свежей disposable PostgreSQL поднят Core `WatchCacheInvalidations`; между двумя отдельными `pg_notify` принудительно завершается его listener backend. | PASS r226 disposable PostgreSQL LISTEN reconnect integration. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| CACHE-006 | После прогрева CAS-сменился published artifact manifest и/или route assignment. | `router.manifests` и `router.routes` инвалидируются; stale match недоступен, при недоступности проверки revision выдача закрывается. | pass |
| CACHE-007 | Публичный locale-зависимый GET с валидной cookie, отдельно с `Accept-Language`; одинаковый запрос с произвольными cookie. | Cookie-вариант отдаёт `Cache-Control: no-store` без `Vary: Cookie`; `Accept-Language`-вариант имеет `Vary: Accept-Language`; arbitrary cookie не создаёт shared-cache вариант. | pass |
| CACHE-008 | GET текстового representation с `Accept-Encoding: gzip`, затем с `Range`, затем conditional GET. | gzip добавляет `Vary: Accept-Encoding`, ETag остаётся тем же; range-ответ отдаётся без сжатия; 304 без тела сохраняет `Cache-Control` и ETag. | pass |
| CACHE-009 | Перед публичным listener включён caching proxy/CDN; запрошены `no-store`-ответ, SSE, form-session и admin-ответы. | Proxy не переопределяет `no-store`, учитывает `Vary`, не кэширует приватные/admin/SSE/form-session ответы. | PASS r229 through disposable nginx. [Acceptance log](../output/e2e/mvp-20261204-r229/cache-proxy-acceptance.log), [cleanup](../output/e2e/mvp-20261204-r229/cleanup-verification.txt). |
| CACHE-010 | Снятие `/metrics` после операций со всеми включёнными кэшами. | Присутствуют все метрики из раздела 8 спецификации; метки только из разрешённого набора без file ID, principal ID, URL, query, locale и User-Agent; `/metrics` отдаёт `no-store`. | pass |
| CACHE-011 | Конфиг с `refresh_interval > 0`, фоновый цикл прогрева и параллельные запросы во время повтора. | Цикл повторяет тот же bounded pipeline без перекрытия, число записей не растёт сверхлинейно, обязательные ошибки повтора не снимают Ready, но видны в метриках. | pass |
| CACHE-012 | Сбор логов и diagnostics во время прогрева, инвалидации и отказов. | В логах и метриках нет ключей, file ID, principal ID, URL, query, locale и пользовательских данных. | pass |
| CACHE-013 | Включённый источник `sources.published_artifacts` с явными слотами, пересечение с inline-ключом, конфликтующие дубли, отсутствующий список, дубли principals/actions и число ключей/paths больше `max_keys`. | Core-ключи выводятся только из server-owned published artifacts, объединяются по file ID, сортируются детерминированно и обрезаются до `max_keys`; неоднозначные слоты, неявный список, дубли авторизаций и списки, превышающие `max_keys`, отвергаются до старта. | pass |
| CACHE-014 | Router warm-up до Ready из сконфигурированных published artifact target-ов; отдельно отключённые цели, фоновый refresh и расхождение route/locale/file identity. | Оба кэша прогреты до первой выдачи, отключённые цели дают `SKIPPED`, refresh не перекрывается, несовпадение identity закрывает выдачу; операции `HIT`/`MISS` и gauge `entries`/`bytes` публикуются для обоих кэшей, метрики содержат только метки `cache`, `tier`, `result`. | pass |

## Конкуренция и устойчивость к нагрузке

Контракт: [SPEC-concurrency](../openspec/specs/concurrency/spec.md). `CONC-001..CONC-012` — независимые input/result scenarios. `CONC-008` прошёл в r201 на disposable PostgreSQL. Остальные сценарии засчитываются только по current-checkout evidence в [QA report](../docs/QA_REPORT.md).

| ID | Вход и предусловия | Ожидаемый результат | Статус |
| -- | ------------------ | ------------------- | ------ |
| CONC-001 | Нагрузка на публичный Router выше `router.concurrency.http.max_in_flight`; в конфигурации явно заданы timeout и лимиты. | Избыточные запросы получают `503` сразу без queueing, p99 принятых запросов не растёт скачкообразно, растёт `zubrium_concurrency_rejected_total{scope="HTTP",reason="GLOBAL"}`. | pass |
| CONC-002 | Два конфига: per-route override больше global и валидный override меньше global; route ID только из startup-конфигурации. | Первый конфиг отвергается до старта; второй уменьшает конкуренцию только для этого маршрута; посетитель не может передать route ID или operation ID. | pass |
| CONC-003 | Искусственно исчерпан `bus.concurrency.max_in_flight`, затем выполняется graceful shutdown с активными dispatch. | `ErrOverloaded` мапится в `503`, скрытой очереди нет; `active.WaitGroup` корректно draining, вызовы завершаются или отменяются по deadline без дублей метрик. | pass |
| CONC-004 | `core.max_connections` меньше бюджета из раздела 7 спецификации. | Запуск отвергается до открытия API; сообщение содержит только имя несоответствия и числа, без секретов. | pass |
| CONC-005 | Много параллельных read-запросов к одному холодному ключу `core.bytes` или `router.manifests`. | Источник прочитан один раз; метрика coalescing показывает одного `LEADER` и `JOINED` waiters; при ошибке leader'а все получают ошибку, stale не отдаётся. | pass |
| CONC-006 | `-race` прогон внутреннего zero-copy path и benchmark hit по объектам разного размера. | Аллокации на hit не растут линейно от размера объекта; мутация `cache.View` или удержание после запроса детектируется как дефект; публичный HTTP-контракт не меняется. | pass |
| CONC-007 | Поток `pg_notify` превышает `batch_size`; отдельно проверен reconnect LISTEN. | Пачка применяется не позже `batch_window`; overflow/reconnect вызывает полный clear; stale запись недоступна; растёт `zubrium_cache_invalidation_batch_total`. | pass |
| CONC-008 | Насыщен пул `media` (`Concurrency=1`), одновременно активны `prerender` (`2`) и `publication` (`1`); конфигурация проверяет бюджет соединений и fail-fast для всех классов. | Только задачи `media` ожидают lease; соседние пулы завершают работы в своих лимитах; суммарные соединения не превышают бюджет; задачи чужого класса не завершаются `handler_unavailable`; после снятия блокировки `media` дренируется. | PASS r226 disposable integration; isolated Media, Prerender and Publication pools completed within configured limits. [Report](../output/test-report-mvp-20261204-r226-integration.json). |
| CONC-009 | Loader получает больше `max_concurrent_commits` и `max_concurrent_session_lookups`. | Избыточные операции получают `503`; состояние upload session и Core не меняется; лимиты upload staging и `commit_timeout` продолжают действовать. | pass |
| CONC-010 | Снятие `/metrics` после нагрузки на HTTP, bus, core storage, loader и worker пулы. | Присутствуют все метрики раздела 12 спецификации; метки только из разрешённого набора; `/metrics` отдаёт `no-store`. | pass |
| CONC-011 | Shutdown во время параллельной нагрузки с отменёнными и успешными операциями. | Admission закрывается, активные операции завершаются или отменяются по deadline, повторный `End`/release не создаёт дубликаты метрик и не роняет процесс. | pass |
| CONC-012 | Проверка topology: один публичный Router listener и глобальный scope, внешний proxy не создаёт дополнительных инстансов. | Ровно один listener и один глобальный scope; новых публичных HTTP-путей и версионных префиксов нет; публичный Core-контракт не изменён. | pass |

## Worker operational acceptance

These nine inputs define the separate operational denominator for Archive, Media and Prerender. Linked functional flows are measured elsewhere; they do not prove bounded resources, cancellation/retry or cleanup.

| ID | Input / expected result | Current status |
| --- | --- | --- |
| WORKER-ARCHIVE-001 | Run archive extraction at configured entry/byte/expansion limits and one step over each bound; reject over-limit input before committing an artifact. | PASS r243; exact bounds succeed, each one-unit-over input is rejected before Core writes; [evidence](qa/evidence/20261205-r243-worker-operational.md), [run](../output/e2e/r243-workerops-20261205/archive-limits-recovery.log). |
| WORKER-ARCHIVE-002 | Cancel extraction and restart/retry the durable task; finish once with the same task identity and no duplicate artifact. | PASS r243; cancelled read returns `context.Canceled`, same durable task identity recovers, exactly two output writes; [evidence](qa/evidence/20261205-r243-worker-operational.md), [run](../output/e2e/r243-workerops-20261205/archive-limits-recovery.log). |
| WORKER-ARCHIVE-003 | Exercise success, failure and cancellation; clean temporary extraction data while retaining any committed immutable result. | PASS r244 twice; success, malformed ZIP and blocked-stream cancellation left no staging leak; prior immutable output stayed byte-identical; source deletion followed commit. [Evidence](qa/evidence/20261205-r244-worker-bounds.md), [first](../output/e2e/r244-workerops-20261205/archive-cleanup-recovery.log), [repeat](../output/e2e/r244-workerops-20261205/archive-cleanup-recovery-repeat.log). |
| WORKER-MEDIA-001 | Run derivative generation at configured concurrency, memory, pixel, stream, frame and output-size bounds; reject or fail closed beyond them. | PASS r244; pixel, stream and output-size over-limit inputs failed without output; a 10-frame source was rejected at max_frames=2 while an exact 2-frame source produced two frames; 3 jobs respected concurrency 2; source, FileSet and staging invariants held. [Evidence](qa/evidence/20261205-r244-worker-bounds.md), [run](../output/e2e/r244-workerops-20261205/media-resource-bounds-final.log), [unit/config](../output/e2e/r244-workerops-20261205/media-worker-tests.log). |
| WORKER-MEDIA-002 | Cancel a derivative and restart/retry its durable task; preserve idempotency and do not publish partial output. | PASS r245; real worker operation was cancelled at its processing gate, durable state survived, a reconstructed handler retried the same task and a second reconstruction replayed the same Core file ID/checksum/size. FileSet held exactly source + one output. [Evidence](qa/evidence/20261205-r245-media-recovery.md), [integration](../output/e2e/r245-media-recovery-20261205/website-red-integration.log). |
| WORKER-MEDIA-003 | Exercise success, failure and cancellation; remove temporary/partial derivatives and retain only committed immutable outputs. | PASS r245; successful output was verified immutable; real FFmpeg rejected a source over the pixel cap and removed staging; cancellation created no output; FileSet and the prior committed output remained unchanged. [Evidence](qa/evidence/20261205-r245-media-recovery.md), [integration](../output/e2e/r245-media-recovery-20261205/website-red-integration.log). |
| WORKER-PRERENDER-001 | Start a production feature under explicit CPU, memory, time and process limits using the isolated Docker runtime. | PASS r248; pinned production feature rendered with CPU/memory/PID/time bounds, no network, verified isolation proof and hydratable HTML. [Evidence](qa/evidence/20261205-r248-prerender-operational.md), [integration](../output/e2e/r248-prerender-ops-20261205/website-red-integration.log). |
| WORKER-PRERENDER-002 | Cancel a prerender and restart/retry the durable build; stale attempts cannot win Router CAS and a retry is bounded. | PASS r248; reconstructed worker replayed the same Coordinator child and immutable manifest; stale Router CAS was rejected, competing artifact stayed active. [Evidence](qa/evidence/20261205-r248-prerender-operational.md), [integration](../output/e2e/r248-prerender-ops-20261205/website-red-integration.log). |
| WORKER-PRERENDER-003 | Exercise success, failure and cancellation; clean staging and failed artifacts while preserving committed immutable artifacts. | PASS r248; success was committed, corrupt input failed before writes, cancellation/deadline left no output or staging and preserved prior bytes/checksum/size. [Evidence](qa/evidence/20261205-r248-prerender-operational.md), [integration](../output/e2e/r248-prerender-ops-20261205/website-red-integration.log). |

Current worker operational acceptance is 9/9: Archive 3/3, Media 3/3, Prerender 3/3. The separate mandatory `DEPLOY-COMPOSE-001` is now PASS 1/1 in r259; see [Compose evidence](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt), [QA report](../docs/QA_REPORT.md) and [active TODO](../docs/TODO-admin-snapshots-content-files.md).


## SQLite Coordinator and upload recovery

The 13 independent input/result scenarios and their evidence are recorded in
[SQLite recovery acceptance](qa/evidence/20261218-sqlite-coordinator-recovery.md).
Both Core versions passed 13/13. This covers isolated SQLite and filesystem
storage, not the deployed Uspilight HTTP service.

## Core v2.0.1 integration

| Input | Expected result | Actual evidence |
| --- | --- | --- |
| Core v2.0.1, PostgreSQL/SQLite/MariaDB × FS/MinIO | Native CDN storage and restart contracts hold | PASS 6/6 [native matrix](https://github.com/Zubrium/cdn/actions/runs/52086514905) |
| SQLite/FS on two CPUs, three parallel 4 MiB uploads, submit and replay after restart | One submission, same IDs and bytes | PASS 1/1, 3/3 digests [native study](https://github.com/Zubrium/cdn/actions/runs/52086514905) |
| CDN Go modules and Admin with Core v2.0.1 | Go checks and Admin typecheck, test, build and lint pass | Local PASS Go 63/63, Admin tests 349/349, build, typecheck, lint |
| Fresh full-profile Compose, two provider-backed pages and Router | Deployment, routes, Lighthouse and cleanup pass | PASS [Compose](https://github.com/Zubrium/cdn/actions/runs/52086514391), pages 2/2, Lighthouse 2/2 |
| WEB-038 and other browser scenarios | All independent checks pass on the published module | [PASS](https://github.com/Zubrium/cdn/actions/runs/52086514833) 34/34, WEB-038 1/1 |
| Stable Core pin | Publish after all Core gates, repeat CDN integration with final tag | PASS [v2.0.1](https://github.com/Zubrium/core/tree/v2.0.1), pin 087be9a, 4/4 workflows |

All six integration rows passed. The separate [Core storage diagnostics](../docs/QA_REPORT.md#core-v201-integration) cover 6/6 smoke configurations and 3/4 passing instrumented peaks. A native matrix pass does not
replace the full browser run. See [QA report](../docs/QA_REPORT.md).

## Feature tree consolidation

| Scope | Result | Evidence |
| --- | --- | --- |
| Tagged Website ledger | 34/49 observed pass locally | [Local verification](qa/evidence/feature-tree-consolidation.md) |
| Hosted feature-tree product and browser | 2/2 pages, 2/2 Lighthouse routes, 1/1 Admin conflict | [Sandbox](https://github.com/Zubrium/cdn/actions/runs/53168189635) |
| Durable per-route outcomes | 1/1 successful and failed target in the same run | [Scenario evidence](qa/evidence/feature-tree-consolidation.md) |
| Full browser ledger and WEB-038 | Not run by this sandbox | [Sandbox](https://github.com/Zubrium/cdn/actions/runs/53168189635) |

### Branch consolidation verification

| Input | Expected result | Actual evidence |
| --- | --- | --- |
| Current full-profile Compose, feature tree and two routes | Deployment, Router, browser, Lighthouse and cleanup succeed | PASS deployment 1/1, Router 1/1, pages 2/2, Lighthouse 2/2, cleanup PASS [Compose](https://github.com/Zubrium/cdn/actions/runs/53171572736) |
| PostgreSQL, SQLite, MariaDB × FS/MinIO | Native product and pinned Core persistence checks succeed | PASS 6/6 [native matrix](https://github.com/Zubrium/cdn/actions/runs/53171576178) |
| Go workspace and full profile | Tests, vet and builds succeed | PASS [build](https://github.com/Zubrium/cdn/actions/runs/53171558955) |
| Full browser ledger, including WEB-038 | Current feature fixtures import and all scenarios run | BLOCKED at setup: obsolete v1 `e2e-page` import; ledger and WEB-038 not reached, cleanup PASS [rerun](https://github.com/Zubrium/cdn/actions/runs/53172587427) |

At final code commit `f4bd09d`, with Core `3c0865235e89`, the
[build](https://github.com/Zubrium/cdn/actions/runs/53175098899),
[native matrix 6/6](https://github.com/Zubrium/cdn/actions/runs/53175102562),
[Compose 1/1 and product browser 2/2](https://github.com/Zubrium/cdn/actions/runs/53175098845)
and [OpenSpec 30/30](https://github.com/Zubrium/cdn/actions/runs/53175098978)
passed. The full browser ledger remains unverified for this pin.

## Headless RC6 candidate at 297992d

| Input | Expected | Result | Evidence |
| --- | --- | --- | --- |
| HCL through mTLS, build and restart | Published page and persisted settings | PASS 1/1 | [Headless](https://github.com/Zubrium/cdn/actions/runs/53286566603) |
| Private health/readiness and public isolation | 204 private, 404 public | PASS 4/4 public paths | [Evidence](qa/evidence/headless-rc6-297992d.md) |
| Native persistence backends | All six combinations | PASS 6/6 | [Persistence](https://github.com/Zubrium/cdn/actions/runs/53286566608) |
| Public feature browser and Lighthouse | Browser and HCL checks pass | PASS | [Browser](https://github.com/Zubrium/cdn/actions/runs/53286566712) |
| Product load smoke | 20 requests/s for 5 s | PASS | [Smoke](https://github.com/Zubrium/cdn/actions/runs/53286566614) |
| Product peak/endurance and physical MultiNode/MultiZone | Separate acceptance | NOT CONFIRMED | [Evidence](qa/evidence/headless-rc6-297992d.md) |
