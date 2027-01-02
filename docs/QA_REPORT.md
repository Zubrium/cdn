## Headless verification: 397c2e0

CDN pins Core `v3.0.0-rc.6` and Crico `v0.1.2`. Local Go checks passed
for 15 modules and the three main profiles (54 commands). The legacy E2E
module skipped 34 live subtests; its parent test passes are not browser
acceptance. Frontend runtime test, lint and build passed. See
[commands and limits](../tests/qa/evidence/headless-local-397c2e0.md).

Core [capacity](https://github.com/Zubrium/core/actions/runs/53302612916)
is in progress. The controlled [CDN PostgreSQL promotion](https://github.com/Zubrium/cdn/actions/runs/53302002419)
passed recovery with request failures during the fault. The four instrumented
CDN shard diagnostics failed; uninstrumented calibration is in progress.
No stable release is approved.

## Headless candidate: current acceptance

The Core pin is `v3.0.0-rc.6`; Crico is `v0.1.2`. HCL publication and
restart, public isolation, browser/Lighthouse, and 6/6 persistence backends
passed. [Headless evidence](../tests/qa/evidence/headless-rc6-297992d.md).
The [73/73 QA gates](../tests/qa/evidence/headless-qa-gates-53d4508.md)
do not establish the 112-scenario ledger or product capacity.

The [600 RPS peak](../tests/qa/evidence/headless-product-peak-53287188019.md)
failed. [Diagnostics and limits](../tests/qa/evidence/headless-product-diagnostics.md)
are separate from release acceptance. Core capacity and physical failover
remain separate gates. No stable release is approved while required gates fail
or remain unverified.

# QA report — CDN

## Headless RC6 candidate

CDN `297992d` pins Core `v3.0.0-rc.6`. Build, HCL, browser, native persistence 6/6 and product smoke passed. See [scenario evidence](../tests/qa/evidence/headless-rc6-297992d.md). Core SQLite FS peak failed its SLO; physical MultiNode/MultiZone is deferred. Peak product acceptance remains separate.

## Core v3 development candidate

Core `3c0865235e89` is pinned as a development pseudo-version. The candidate
is not release-ready. Published RC acceptance and physical MultiZone
verification remain open.

| Check | Evidence |
| --- | --- |
| OpenSpec | [27/27](https://github.com/Zubrium/cdn/actions/runs/52579348606) on `569d70d` |
| Go workspace and full profile | [PASS](https://github.com/Zubrium/cdn/actions/runs/52579348549) on `569d70d`; [repeat](https://github.com/Zubrium/cdn/actions/runs/52582370818) on `612a903` |
| Compose and mTLS prerender | [PASS](https://github.com/Zubrium/cdn/actions/runs/52579348777) on `569d70d` |
| Native persistence | [PASS](https://github.com/Zubrium/cdn/actions/runs/52579348849) on `569d70d` |
| Full browser | [PASS](https://github.com/Zubrium/cdn/actions/runs/52582370827) on `612a903` after isolating autosave in UI-POL-006 |
| Python QA and template shell | 91/91 and 2/2, see [local checks](../tests/qa/evidence/20261229-cdn-consolidation.md) |

The browser run on `569d70d` [failed](https://github.com/Zubrium/cdn/actions/runs/52579348543)
because autosave could race the navigation assertion. The test now simulates
a failed save while checking local recovery and server immutability. The only
code difference between the two tested revisions is that browser test.
The 24 release scenarios remain open. See the [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Historical Core v2.0.1 integration

At `087be9a`, CDN pinned `github.com/Zubrium/core/v2 v2.0.1`.
Local checks with GOWORK=off ran go test, go vet and go build in 20 modules
(60/60) plus main with -tags=full (3/3). Admin typecheck, test (349/349),
build and pnpm lint passed. Centralized Website and Archive tests passed with
the overlay from tests/go-overlay.py. CI uses the pinned Core test mapping,
including package-private probes, in a disposable module copy.

| Isolated v2.0.1 workflow | Result |
| --- | --- |
| [Go CI](https://github.com/Zubrium/cdn/actions/runs/52086514904) | Pinned Core tests, coverage and full-profile build PASS |
| [Native storage](https://github.com/Zubrium/cdn/actions/runs/52086514905) | 6/6 and cleanup PASS |
| [Compose](https://github.com/Zubrium/cdn/actions/runs/52086514391) | Deployment 1/1, path-only smoke 1/1, provider pages 2/2, Lighthouse routes 2/2, cleanup PASS |
| [Full browser](https://github.com/Zubrium/cdn/actions/runs/52086514833) | 34/34 checks across 32 scenario IDs, WEB-038 lost acknowledgement and two restarts 1/1, cleanup PASS |

The media regression test rejected a valid worker result before the fix.
Website now validates the shared worker contract. Admin accepts omitted
optional runtime lists and rejects missing origins. The fixture explicitly
declares origins. The original transient HTTP 503 was not independently
attributed to the result-version mismatch.

The native matrix ran one synthetic SQLite/FS study on two CPUs via
`python3 tests/qa/run-persistence-backends.py`. Three concurrent 4 MiB
ISO BMFF payloads were submitted together and replayed after process restart
using the original key. One deterministic submission, three unchanged file
IDs and 3/3 matching SHA-256 digests. This checks transport and persistence,
not media decoding or sustained load.

The [candidate media check](https://github.com/Zubrium/cdn/actions/runs/52058647612/attempts/2)
timed out while clicking a transient refresh button. The check now verifies
the selected child URL and persisted media after reload. The independent
E2E TypeScript check passed after narrowing Lighthouse audit details.
The final Compose job covered providers. The full browser job covered
WEB-038 and the browser ledger separately.

[Core recovery evidence](https://github.com/Zubrium/core/blob/v2.0.1/docs/CORE-V2-RECOVERY.md)
covers 18/18 recovery probes. Typed SQL disconnections during Coordinator
claim no longer immediately terminate the pool. The original SQLite incident
remains unattributed. The Core SQLite fixture passed 80 RPS for 15 minutes
and 64 RPS for two hours on both FS and MinIO. SQLite/MinIO missed the
80 RPS two-hour p99 threshold by 1 ms. These are isolated Core rates.

[Instrumented Core runs](https://github.com/Zubrium/core/blob/76958038aaee624f7f89d18b5015529c30093a3b/docs/CORE-V2-DIAGNOSTICS.md)
covered six pool probes and four SQLite peaks. Three peaks passed.
FS at 300 RPS stopped early with 555 HTTP 503 responses in 8,562 requests.
All five sampling windows with interactive rejections also had writer waits
and commits over 100 ms. The host contribution remains unknown. These
shorter runs do not establish CDN throughput or extend the endurance limit.

## Unified persistence — Core v1.4.0-rc.6

The [native backend matrix](https://github.com/Zubrium/cdn/actions/runs/50940534380)
passed 6/6 combinations. The [full browser run](https://github.com/Zubrium/cdn/actions/runs/50942993982)
passed 34/34 subchecks across 32 unique IDs and WEB-038 crash recovery 1/1.
The separate [provider run](https://github.com/Zubrium/cdn/actions/runs/50940533792)
passed 2/2 published pages and Lighthouse routes. Compose verified deployment,
mTLS workers, path-only routing and cleanup. [CDN CI](https://github.com/Zubrium/cdn/actions/runs/50942993973)
passed at `be19d56`. Core PostgreSQL outage and module-write race checks passed
[Core CI](https://github.com/Zubrium/core/actions/runs/50941045812).

Core runtime combinations, directed transfers and interrupted transfers each
passed 6/6, failure cases 18/18 and synthetic Atlas upgrades 3/3. The
[Core verification](https://github.com/Zubrium/core/blob/main/docs/PERSISTENCE-VERIFICATION.md)
records profiling and remaining performance variance. Mixed PostgreSQL throughput
was 11.3–14.4% below v1.3.1 in three RC6 samples. AWS S3 and a subsequent
released Atlas revision remain unverified. MinIO is S3-compatible.
The [published Core race matrix](https://github.com/Zubrium/cdn/actions/runs/50946742839)
passed 6/6. Individual PostgreSQL samples showed module reads -10.0%, file
reads -10.4% and sessions +9.7%. Each operation had one sample, so the cause
remains unconfirmed.
See [commands and evidence](../tests/qa/evidence/unified-persistence-rc6.md).

## Module data storage — Core v1.3.1

All 18 CDN namespaces explicitly use persistent storage. The CDN bus rejects
other modes and process-local revisions. Core provides bounded ephemeral storage
for consumers with disposable data. No CDN durable namespace was moved to memory.

The focused acceptance checks passed on disposable SQLite/FS and PostgreSQL
with an S3 emulator. See [commands, results and limits](../tests/qa/evidence/20261221-module-data-modes.md)
and the [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md#module-data-storage--core-v131).
Core performance and lock measurements are in the [Core report](https://github.com/Zubrium/core/blob/v1.3.1/docs/MODULE-DATA-PERFORMANCE.md).

## Credential session storage

The session contract was introduced in [v1.2.0](https://github.com/Zubrium/core/tree/v1.2.0). The current pin is v1.3.1.
CDN uses persistent sessions explicitly. The HTTP API rejects a mode selector.
The focused disposable SQLite/FS test covered 8/8 input/result checks in
[the acceptance matrix](../tests/ACCEPTANCE-MATRIX.md#credential-session-storage--core-v120).

| Check | Result |
| --- | --- |
| Core unit, lint, PostgreSQL/SQLite e2e, Go test/vet/build | PASS |
| Core session race tests | PASS |
| Core GitHub Actions | [Go](https://github.com/Zubrium/core/actions/runs/50786568801), [integration](https://github.com/Zubrium/core/actions/runs/50786568808), [Atlas](https://github.com/Zubrium/core/actions/runs/50786568647), [load](https://github.com/Zubrium/core/actions/runs/50786568730) PASS |
| CDN `make lint-core-boundary`, `make vet`, `make test`, `make test-full`, `make test-dev-fixtures` | PASS |
| Merged CDN `make coverage` | PASS, CDN 52.0%, Core 74.1% statement coverage |
| CDN WEB-018 disposable PostgreSQL/S3-mock integration | PASS |
| CDN `make build`, `make build-full`, `make build-router`, `make build-dev-fixtures` | PASS |
| CDN `QA_ENV_FILE=<disposable> sh tests/qa/run-core-acceptance.sh run` | PASS, private PostgreSQL 17.5, Atlas 1.3.0, SQLite/FS, S3 mock |
| CDN focused `go test -race -overlay=<temporary> -run 'TestAdminPersistentSessionsAcrossRestartAndRevocation\|TestResolveRequiresExplicitEphemeralSessionCapacity' ./internal/composition ./internal/config` from `main` | PASS |
| CDN Python QA tests and Coordinator/cache/concurrency unit runners | PASS |

The CDN browser transport remains responsible for Origin, CSRF and cookies.
[Verification details](../tests/qa/evidence/20261221-session-storage.md).
The merged checkout passed the Go profiles, Python QA (82/82), focused race,
PostgreSQL recovery and WEB-018 checks. The disposable cluster was stopped,
its port closed and its temporary directory removed. No real participant
data was used. Full Compose/browser acceptance and
real-S3 tests were not run for this session change.

## Core repository layout

`dev_v2` pins Core `v1.2.0`. Core owns its embedded migrations and centrally
organized test sources. Local CDN tests, full profile, vet, build and 82 Python
QA tests passed. Core PostgreSQL integration passed in
[Core CI](https://github.com/Zubrium/core/actions/runs/50500770336).
Real S3 was skipped. See [commands and scope](../tests/qa/evidence/20261219-core-layout.md).

## SQLite Coordinator and upload recovery

Core contention and interrupted-upload regressions passed 13/13 independent
local scenarios in both the standalone Core and dev_v2 Core. Go test, vet, build
and focused race checks passed. The original production incident remains
unconfirmed. [Commands and scope](../tests/qa/evidence/20261218-sqlite-coordinator-recovery.md).

## Router static target replacement

Регрессия воспроизведена до исправления. JSON target без внутренних revision
сохранялся с locale revision 0; последующее чтение завершалось ошибкой.

- Go overlay: `TestReplaceTargetPersistsLocaleRevisionsFromWireTarget` и
  `TestReplaceTargetInitializesLocaleWhenChangingTargetKind` проверяют
  чтение, разрешение, сохранение ревизий и последующий locale CAS.
- Выполнены `go test`, `go vet` и `go build` для `engines/router`,
  `presentation/router` и `pkg/contracts`.
- На отдельном disposable full-profile Docker-контейнере с SQLite/FS
  проверены HTTP create, PUT target, GET/list, публичная выдача нового HTML
  и отклонение stale CAS с 409. Рабочая база не использовалась.


## Feature providers — UI-kit and public API — `dev_v2`, 8 December 2026

Провайдеры интегрированы в `dev_v2` поверх версии с shell/template snapshot.
Focused-приёмка дала **9/9** независимых input/result сценариев для
manifest/ZIP, graph resolver, snapshot lock, prerender, runtime host, cancellation
и Admin selector. После интеграции отдельно проверена совместимость exact
provider lock с revision/digest/tree общей shell: **1/1**. Затем production
Compose/mTLS + Router/browser E2E прошёл **1/1 независимый сценарий на 2/2
страницах и 2/2 Lighthouse routes**. Source SHA hosted run —
`3ed67899ed1f276161398d5bb85e8235df21c263`; текущий HEAD `fe41d61` отличается
только тестовым TLS fixture в QA helper, feature runtime и production E2E код
не менялись. Подробности, команды и ограничения: [Compose/browser evidence](../tests/qa/evidence/20261208-feature-provider-compose.md).
Подробности: [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и
[provider evidence](../tests/qa/evidence/20261207-feature-providers.md).

- Для `engines/website`, `pkg/contracts`, `presentation/admin/sites`,
  `workers/prerender` и `main` отдельно выполнены `go test`, `go vet` и
  `go build ./...` с acceptance overlay
  `/tmp/website-engine-feature-providers-20261207-red/overlay.json` — **15/15
  PASS**. Для `main` те же команды с `-tags=full` — дополнительно **3/3 PASS**;
  всего **18/18 Go-команд PASS**.
- Из `frontend/`: Admin typecheck, test (**350/350 тестов, 73/73 файла**),
  production build и ESLint — **4/4 PASS**. Vitest выводил существующие
  React server-renderer `useLayoutEffect` warnings; suite завершилась успешно.
  Vite обновил tracked `pkg/static/dist/index.html`; оба asset URL проверены
  на наличие созданных сборкой файлов.
- `node --check pkg/featurehost/runtime.mjs` и
  `node --check workers/prerender/runner.mjs` прошли.
- Hosted disposable Compose run 47966512776 собрал full-profile product и
  Prerender images из tested checkout, прошёл configuration/preflight,
  sandbox mTLS, readiness, path-only Router smoke, публикацию immutable
  artifacts и browser/Lighthouse assertions. Созданные данным run Docker
  context/project, контейнеры, network, volumes, images, staging tree и все
  loopback listeners удалены; cleanup evidence подтверждает нулевые остатки.
- Lighthouse 12.8.2 для обеих страниц: performance **1.00**, accessibility
  **1.00**, best practices **0.96**, SEO **1.00**. Порог E2E — performance
  `>=0.80`, accessibility `1.00`, best practices/SEO `>=0.90`. Обе страницы
  прошли. Единственная score-affecting находка — не настроенный запрос браузера
  `/favicon.ico` (404), который Lighthouse относит к `errors-in-console`; он
  снижает best-practices до 0.96, но не связан с provider lifecycle. Прогон
  подтверждает feature-provider сценарий, не полную готовность системы.

## Shop Engine — 17 December 2026

**10/10 Shop scenarios passed** for the acceptance ledger. The live run used
PostgreSQL, filesystem storage, Coordinator, Website and Chromium with real
GitHub releases. GitHub App installation/token exchange was simulated.
The disposable Admin remains available at the user's request. See the
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md#shop-engine) and
[verification evidence](../tests/qa/evidence/20261217-shop-engine.md).
Production GitHub App authentication and run cleanup remain unverified.

## Page feature trees — 16 December 2026

**12/12 TREE scenarios passed** for the page feature tree scope. Real disposable
Compose acceptance imported seven ZIPs, built two inherited pages, verified
shared button library pins, rejected an incompatible API, and preserved the
active route after a failed render. Live Admin checked preview, updates,
conflict and unsaved changes. Durable publication produced one successful
and one preserved failed route. Cleanup passed.

Lighthouse on both delivered pages scored performance 1.00, accessibility
1.00, best practices 0.93 and SEO 0.90. Admin passed 326/326 tests, typecheck,
build and ESLint. Focused Go checks passed 15/15 plus full-profile main
test/vet/build. The [Core run](https://github.com/Zubrium/cdn/actions/runs/49892183097)
and [sandbox run](https://github.com/Zubrium/cdn/actions/runs/49892182928)
passed at `bb8d4f7`; the [focused verification](https://github.com/Zubrium/cdn/actions/runs/49888548870)
passed at `961d4fa`. See [commands and limitations](../tests/qa/evidence/20261216-feature-trees.md).
Two historical tagged placeholder subtests were skipped. This result applies
to the TREE scope and does not establish whole-system release readiness.

## Historical results

## Website global document shell — current checkout, 7 December 2026

Shell implementation and the first static/browser checks were run from dirty
checkout `dev_v2` at base HEAD `5493dc9`; the tested tracked implementation was
then committed as `f09c5dc` and is the current checkout. A later disposable
integration run from that same tested source is recorded in
[site-shell integration evidence](../tests/qa/evidence/20261207-site-shell-integration.md).
Scope — согласованная общая visual HTML shell для Website pages:
revisioned draft → явная публикация по настроенным targets; page SEO остаётся
в настройках страницы; CSP/runtime/system markers управляются системой.
Знаменатель — **9 независимых сценариев, 9/9 PASS**. Полный список
входов, ожидаемых и фактических результатов находится в
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md#website-global-document-shell--current-checkout).

- `pkg/`, `engines/website/`, `workers/prerender/` и
  `presentation/admin/sites/`: из каждого каталога прошли
  `go test -count=1 -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`,
  `go vet -overlay=/tmp/website-shell-prerender-overlay-final.json ./...` и
  `go build -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`.
  Overlay добавляет тестовые файлы из `tests/go/` к отдельным Go-модулям.
  Отдельный свежий запуск worker acceptance с временным overlay из всех семи
  `tests/go/workers/prerender/*_test.go`: **26/27 верхнеуровневых тестов PASS,
  1/27 SKIP**, `go vet` с тем же overlay PASS. Пропущен только
  `TestDockerWorkerPublishesPinnedLifecycleArtifact`: не задана отдельная
  digest-pinned disposable image/executor. Тест подготовки exact shell,
  проверенного CSS asset, checksum/SRI и hydratable markup выполнен.
- `main/`: default и full-profile прошли все шесть команд отдельно:
  `go test -count=1 -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`,
  `go vet -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`,
  `go build -overlay=/tmp/website-shell-prerender-overlay-final.json ./...` и
  тот же набор с `-tags full`. Дополнительно shell stale-race
  integration suite скомпилирован с
  `-tags full,website_acceptance,website_orchestration_acceptance -run '^$'`;
  selector не исполнял test body.
- Admin: typecheck прошёл; Vitest — **339 passed / 73 files**; ESLint — без
  ошибок; production build завершился успешно через Vite с `--outDir
  /tmp/website-admin-shell-build-20261207-final`, не переписывая
  `pkg/static/dist/index.html`.
- `python3 tests/qa/scenario-ledger.py tests/qa/website-scenarios.json`:
  **50/50 covered, 0 gaps, 0 blocked; 50 pass, 0 not_run**. The command was
  rerun after recording the disposable shell result.
- Playwright UI использовал Admin Vite из этого checkout на
  `127.0.0.1:52947`, отдельные browser contexts и in-memory API fixtures.
  Shell editor flow подтвердил структуру, reorder, preview, unsaved guard,
  mock partial publish/retry, CSRF header и мобильное состояние 390px.
  Отдельный media flow подтвердил cancellation, CSS/JS MIME filtering и
  preservation старого CSS ID после намеренно injected 503; browser `pageerror`
  равен 0. Полный flow и screenshot — в
  [shell evidence](../tests/qa/evidence/20261207-site-document-shell-publication.md)
  и [mobile capture](../tests/qa/evidence/20261207-site-document-shell-mobile.png).
- API proxy target `127.0.0.1:52948` был недоступен (`ECONNREFUSED`); все UI
  запросы перехватывались Playwright. Живой Admin/API на `127.0.0.1:18180`,
  PostgreSQL, S3, Docker/VM, buckets, volumes и пользовательские данные не
  использовались. Vite был остановлен, listener `52947` после остановки
  отсутствовал, два созданных browser tabs закрыты; пользовательский tab
  оставлен без изменений.
- Проверка alternative runtimes: доступные Docker contexts используют локальные
  Unix sockets; текущий OrbStack и существующие contexts не запускались.
  Colima показал только прежние остановленные profiles `codex-r148-routercas`
  и `codex-r153-uipol`; существующий Podman SSH connection не подтверждён как
  disposable и не использовался. В списке Cloud есть runnable default без
  repository и environment `website`, настроенный на `main`, но не runnable;
  ни один из них не является доступной изолированной средой для текущего
  dirty checkout.
- Follow-up run `site-shell-20261207-d6302134` executed shell publication
  fan-out and stale pre-activation checks against disposable PostgreSQL/S3;
  exact resource and cleanup evidence is linked above. It used the real Core
  persistence, Coordinator, production publication handlers and Router CAS,
  but injected a deterministic build workflow; it did not start the Docker/mTLS
  prerender worker. At the time this report was updated, host free space was
  `13 GiB`, below the `14 GiB` preflight threshold for another identical local
  run, so no rerun was attempted. Wider Website release readiness is not
  implied by shell's 9/9 result.

## Page template v2: typed custom fields and explicit bulk apply — 7 December 2026

Проверка относится к текущему checkout ветки `dev_v2`, HEAD `cc3e10e` плюс
рабочее дерево. Она закрывает отдельный follow-up для шаблонов: типизированные
page custom fields, независимую материализацию и opt-in multi-page apply.
Знаменатель follow-up — **3 независимых сценария, 3/3 PASS**; Website ledger
содержит 44/44 покрытых записи без gaps/blocked entries. Детальные входы и
ограничения — в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и
[page-template evidence](../tests/qa/evidence/20261207-page-templates-v2.md).

- `engines/website`: `go test ./...`, `go vet ./...`, `go build ./...` — 3/3
  PASS; отдельно `TMPDIR=/tmp tests/qa/run-website-red.sh unit` прошёл с overlay,
  подтвердив WEB-043/044 и зарегистрированные unit-сценарии. Selector
  `TMPDIR=/tmp tests/qa/run-website-red.sh contract` также прошёл.
- Из `main/` свежий OpenAPI contract selector прошёл: структуры YAML, HTTP
  operation registration, уникальность operation IDs и Website Go DTO fields.
- Admin из `frontend/`: typecheck, test, build и ESLint — 4/4 PASS; полная
  Vitest suite — **326/326 тестов в 71 файле**.
- Browser: текущий Admin на `127.0.0.1:5187`, Playwright перехватывал все
  `/api/admin/*` и использовал in-memory fixtures. Preview/copy/confirmation и
  per-page result report прошли; ответ B=`409` — намеренный fixture conflict.
  Это UI/client contract evidence, не live HTTP/PostgreSQL integration. Mock
  success status был `201`, тогда как OpenAPI задаёт `202`.
- Worker/app stack, внешние API, БД, buckets, Docker volumes и пользовательские
  данные не использовались. Один browser console resource error соответствует
  ожидаемому mocked `409`; во время source-template save fixture повторил ID и
  вызвал React duplicate-key warning. Сведения сохранены в evidence.

Результат **3/3 относится только к зафиксированному template follow-up**. Он не
обновляет продуктовую готовность всей системы и не заменяет live API acceptance.

## Page templates v3: complete shell snapshot per template — 7 December 2026

Проверка для текущего working tree ветки `dev_v2`, `HEAD 5493dc9`; dirty
пользовательские изменения сохранены. Знаменатель — **6 независимых сценариев,
6/6 PASS**: пять application/HTTP acceptance сценариев
`TEMPLATE-SHELL-001..005` и один browser UI сценарий
`UI-TEMPLATE-SHELL-001`. Контракты требуют полный `document_shell` в schema v3;
v1/v2 остаются читаемыми до явной миграции из текущего global draft. Применение
page template остаётся page-only; перенос его оболочки в global draft —
отдельное действие, а публикация запускается отдельно. Подробные входы,
результаты, ограничения и screenshots: [template shell v3 evidence](../tests/qa/evidence/20261207-template-shell-v3.md).

- Application acceptance `TestPageTemplateShellAcceptance` — **4/4 PASS**:
  digest/validation, v1/v2 migration and preservation, stale/racing revision
  conflict with refresh-and-retry, page-only materialization/application.
- HTTP `TestPageTemplateShellMigrationHTTPAcceptance` — **1/1 PASS**:
  required revision distinguishes omitted from explicit `0`, exact `If-Match`
  and ETag behavior.
- Relevant Go module matrix: `engines/website`, `pkg`,
  `presentation/admin/sites`, `workers/prerender`, and `main` each passed
  `go test ./...`, `go vet ./...`, `go build ./...`; `main` passed all three
  again with `-tags=full` (**18/18 module commands PASS**). The prerender module's
  default package test reports `[no test files]`; separate current-checkout
  overlay acceptance ran 26/27 tests with one Docker lifecycle skip and passed
  `go vet`. Static Admin
  operation allowlist test, overlaid OpenAPI structure/operation/DTO selectors
  and focused Website application acceptance also passed.
- Admin from `frontend/`: typecheck, test, build and the prescribed `pnpm lint`
  — **4/4 PASS**; Vitest **342/342 tests in 73/73 files**. Build generated the
  expected Admin assets in `pkg/static/dist/`.
- Browser QA used this checkout's Vite app at loopback `127.0.0.1:53279`; every
  Admin API request was intercepted and answered from in-memory fixtures. Legacy
  migration moved revision `1 → 2`; shell promotion sent only a draft `PUT` with
  `If-Match: "0"`, and the UI confirmed publication was not launched. No live
  service, database, bucket, volume or user data was used.
- At `390×844`, the shell editor originally overflowed its `358px` dialog: nested
  grid content measured `403px`. Adding `min-w-0` to the editor form and its
  document/inspector grid items reduced the content to `316px`; horizontal
  overflow is gone. At `1280×900`, the editor fits a `1152px` dialog. Keyboard
  tab navigation and visible focus ring were confirmed. Browser console errors:
  **0**.
- The first direct ESLint invocation used an incorrect config root; the project
  `pnpm lint` script ran from the configured repository root and passed. Early
  fixture requests to `/api/files` returned three `500`s before a file fixture
  was installed; subsequent picker requests returned `200`, and this did not
  involve a live API.

Website scenario ledger after the feature-provider Compose run:
**51/51 covered, 51/51 execution PASS, 0 not_run**. Global shell acceptance is
**9/9**; feature-provider production acceptance is **1/1 scenario** over two
pages/routes. These scoped results do not mean the wider system is ready at
100%; remaining module checks and deployment scenarios are tracked in the
sections below.

## Текущее изменение: snapshot lifecycle и библиотека шаблонов — 7 декабря 2026

Проверка относится к текущему checkout ветки `dev_v2`, base `7a693c2`, и
сфокусирована на создании/финализации snapshot, service identity Website и
отдельном Admin workflow шаблонов страниц. Знаменатель — **5 независимых
сценариев, 5/5 PASS**: конфигурация credential, live snapshot fork, navigation,
создание страницы из шаблона и разделение публичной template revision от
глобальной Core revision. Детальные входы, результаты, resource inventory и
ограничения — в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и
[snapshot/template evidence](../tests/qa/evidence/20261207-snapshot-templates.md).

- `engines/website`: test/vet/build — **3/3 PASS**; тесты запускались через
  актуальный внешний `tests/go` overlay.
- `main`: default и `-tags=full`, test/vet/build — **6/6 PASS**; config
  regression подтверждает обязательную Website service identity.
- Admin из `frontend/`: typecheck/test/build/ESLint — **4/4 PASS**;
  Vitest **315/315** в **68/68** файлах.
- QA setup helpers: **14/14** Python unit tests, Node syntax check и Bash
  syntax check — PASS.
- Disposable full binary: Compose app `healthy`, `/healthz=204`, `/readyz=204`,
  один loopback Admin/API listener на `18180` и один Router listener на `18181`.
  Стек и его disposable SQLite volume оставлены запущенными для проверки
  пользователем; Vitasil и внешние ресурсы не затрагивались.

Эти результаты подтверждают только объявленный snapshot/template scope и не
обновляют оценки готовности остальных модулей или историческую полную
приёмку. Готовность всей системы на 100% не заявляется.

## Admin design editor: feature-owned tokens — 7 декабря 2026

Дополнительные проверки относятся к рабочей копии `dev_v2`, HEAD `cc3e10e`.
Редактор теперь показывает только токены из pinned feature manifests; legacy
base-token ссылки превращаются в literals при подготовке новой редакции, а
исторический snapshot остаётся неизменным. Feature может объявить отдельные
токены для светлого и тёмного оформления. Детали поведения, входы и результаты
команд — в [design-token evidence](../tests/qa/evidence/20261207-design-token-editor.md).

- Целевые Admin unit tests — **7/7 PASS**; полная Admin test suite —
  **325/325 в 70 файлах PASS**; ESLint изменённых design-system файлов — PASS.
- TypeScript проверка E2E спеки — PASS; E2E сценарий обновлён, но live browser
  проверка на disposable target не запускалась.
- На первом design-token проходе общий Admin typecheck был заблокирован
  ошибками типов в изменённом `PageTemplatesPage.tsx` (строки 386–399). В
  последующем текущем рабочем дереве эти ошибки исправлены; свежие typecheck,
  build и полный ESLint проходят. Полный Admin suite на текущем дереве —
  326/326 в 71 файле; точный template follow-up описан в разделе выше.

Эта проверка не обновляет готовность остальных модулей и не означает полной
приёмки Website Engine.

## Изменение Core local storage — evidence от 5 декабря 2026

Проверка 5 декабря 2026 года относится к checkout `readiness-20261123`,
`HEAD b5da10697a4c475e8fe5c50bd87a2f4537055b89`; она предшествует текущему
checkout `dev_v2`. Пользовательские `.claude/` и
`.idea/LanguageServersSettings.xml` в эту проверку и staged changes не входят.

- Целевой Core scope: **11/11 независимых сценарных групп PASS**, включая 4/4
  сочетания PostgreSQL/SQLite × S3/FS и 4/4 конфигурационных подкомбинации.
- Go: **66/66** обязательных команд PASS — `test`, `vet`, `build` отдельно в
  каждом из 21 модулей, плюс все три команды `main` с `-tags=full`. Тесты
  включали внешний `tests/go` overlay.
- Disposable PostgreSQL acceptance: 2/2 fresh-database сценария PASS;
  SQLite/S3 и PostgreSQL/S3 используют in-process S3 protocol mock, внешние
  buckets не создавались.
- Созданные этим прогоном container, network, два PostgreSQL database и
  временный каталог удалены; cleanup проверен после удаления.

Детали входов, ожидаемых/фактических результатов, команд, resource inventory и
cleanup приведены в [Core local-storage evidence](../tests/qa/evidence/20261205-core-local-storage.md)
и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md). Это даёт 100% только
для объявленного Core local-storage scope. Product-wide браузерная и Compose
приёмка ниже подтверждена на прежнем checkout и здесь заново не выполнялась;
готовность всей Website Engine на 100% по этим результатам не утверждается.

## Результаты прежнего product-wide baseline (исторические)

Следующие результаты относятся к проверенной code/test базе
`451df724ec16df569d906150cd93fceb97e2b94d`, а не ко всем изменениям текущего
checkout. Их можно использовать только для кода, не затронутого этим Core
storage изменением. На исходном baseline `c10491c89d0a89d5da99c6d87807bae28e0f3508`
обновлялись QA runner, build/CI и acceptance smoke; детали сохранены ниже.

## Исторический итог baseline

- Объявленный функциональный input/result scope: **186/186 PASS**.
- Отдельный обязательный full-profile Compose deployment gate: **1/1 PASS** в свежей изолированной среде r259. С учётом gate — **187/187 объявленных обязательных пунктов PASS**.
- DEPLOY-COMPOSE-001 прошёл `--check-config`, полный startup, sandbox preflight, `/healthz`, readiness, проверку единственного публичного Router listener и path-only Admin/browser smoke. Очистка проверена независимо; созданные этим запуском ресурсы удалены.
- Статус MVP: **приёмка по объявленному scope закрыта**. 100% относится только к зафиксированным независимым сценариям и deployment gate, а не к statement coverage или неописанным вариантам поведения.

## Проверки прежнего checkout `451df72`

| Область | Команда / результат | Evidence и ограничения |
| --- | --- | --- |
| Go modules | После обновления документации выполнены отдельно из каждого каталога 21 модуля: `go test ./...`, `go vet ./...`, `go build ./...` — 63/63 PASS; в `main/` команды `test/vet/build` с `-tags=full` — ещё 3/3 PASS. Всего 66/66 на Go 1.26.4. Переменные `TEST_*` и database URLs в процессы не передавались, поэтому неизвестные БД не использовались; disposable PostgreSQL/S3 acceptance указаны отдельными строками matrix. На SHA `451df72` Core CI дополнительно прошёл `make vet`, `make coverage`, `make build`, `make build-full`, `make build-dev-fixtures`, `make test-dev-fixtures` и production-image build. | [Свежая сводка и логи r260](../output/e2e/r260-final-20261205-164106/summary.tsv), [Core CI run 47542186805](https://github.com/Zubrium/cdn/actions/runs/47542186805). |
| Admin | После обновления документации, из `frontend/`: `pnpm --filter @website-engine/admin typecheck`, `test`, `build`, `pnpm lint` — 4/4 PASS; Vitest 303/303 в 64 files. | [Свежая сводка r260](../output/e2e/r260-final-20261205-164106/admin-summary.tsv), [логи](../output/e2e/r260-final-20261205-164106). |
| Website integration r252 | `tests/qa/run-website-red.sh integration` — exit 0, 6/6 зарегистрированных fixtures PASS. Включает Archive 3/3, Media 3/3, Prerender 3/3, Content, retirement и publication fan-out. | [Run log](../output/e2e/r249-live-20261205/r252-website-red-integration.log), [preflight](../output/e2e/r249-live-20261205/r252-integration-preflight-manifest.txt), [cleanup](../output/e2e/r249-live-20261205/r252-integration-cleanup-verification.txt). |
| Browser/E2E r251 | `tests/qa/run-website-router-e2e.sh` — 32/32 уникальных Playwright IDs PASS. Дополнительно: WEB-038 после двух process restarts, LOADER-005, CACHE-009 через disposable nginx и FORMS-LIVE-010 после restart. | [Playwright](../output/e2e/r251-e2e-20261205/playwright.log), [WEB-038](../output/e2e/r251-e2e-20261205/website-build-recovery-runner.log), [Loader](../output/e2e/r251-e2e-20261205/loader-resume.log), [cache proxy](../output/e2e/r251-e2e-20261205/cache-proxy-acceptance.log), [Forms](../output/e2e/r251-e2e-20261205/forms-live-010.log), [cleanup](../output/e2e/r251-e2e-20261205/cleanup-verification.txt). |
| Observability scenarios | r227 disposable Collector/OpenObserve stack: 1/1 integration gate и OBS 10/10 PASS. Это подтверждает observability contract, но само по себе не подтверждает Compose startup приложения. | [Report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| Full-profile Compose acceptance r259 | GitHub-hosted Ubuntu 22.04, run `47542283641`, checkout `451df72`; preflight свободного места 85.71 GiB (минимум 14 GiB). Disposable Compose full profile прошёл проверку конфигурации, product-image build, выделение и аутентификацию отдельных Router/Forms/Content credentials, sandbox image/mTLS preflight, startup, `/healthz=204`, readiness `204`, ровно один public listener и browser `E2E-ROUTER-006` — 1/1 PASS. Host/app/executor staging совпали: `/var/lib/zubrium` → `/var/lib/zubrium`, `prerender.staging_directory=/var/lib/zubrium/prerender`, UID:GID 1000:1000, mode 0700. | [Preflight manifest](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [config check](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/application-config-check.txt), [sandbox](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/sandbox-docker-probe.txt), [health/readiness](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/health-readiness.txt), [Router smoke](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/path-only-router-browser-smoke.txt), [status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt). |
| Cleanup r259 | Точный Compose project, контейнеры, network, volumes, уникальные images, Docker context, staging root, private run root и порты проверены; остаточных run resources нет. | [Cleanup verification](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt). Ресурсы посторонних окружений не входили в cleanup scope. |

## Историческая оценка модулей baseline

Процент — оценка готовности модуля по свежей реализации, независимому input/result scope и проверкам из таблицы. Для модулей без собственного acceptance знаменателя оценка консервативна и опирается на связанные browser/integration flows; она не означает полного покрытия всех возможных сценариев.

| Модуль | Готовность | Evidence / граница оценки |
| --- | ---: | --- |
| `core` | 100% | 3/3 Go checks; CORE 1/1, Coordinator 31/31, Core cache 9/9 на disposable PostgreSQL. |
| `engines/website` | 100% | 3/3; WEB 42/42, current integration fixtures и feature import. |
| `engines/content` | 100% | 3/3; Content formal 5/5, workspace 13/13, recovery и live HTTP replay. |
| `engines/forms` | 100% | 3/3; Forms 15/15, attachments, session expiry/revocation и restart recovery. |
| `engines/loader` | 100% | 3/3; LOADER 5/5, включая multipart resume после restart. |
| `engines/router` | 100% | 3/3; Router acceptance 8/8 и точечный legacy cleanup 1/1. |
| `workers/archive` | 100% | 3/3; Archive operational 3/3 и лимиты/отмена/cleanup. |
| `workers/media` | 100% | 3/3; Media operational 3/3 и recovery/cleanup; browser picker flow прошёл. |
| `workers/prerender` | 100% | 3/3; operational 3/3, bounded render/retry/CAS прошли; production sandbox preflight и full-profile startup подтверждены r259. |
| `presentation/router` | 100% | 3/3; path/cache/CAS scope 14/14; public listener и file delivery проверены в disposable E2E. |
| `presentation/admin/sites` | 100% | 3/3; выделенные Website browser flows прошли, включая snapshots, design tokens, unsaved changes и responsive sizes. |
| `presentation/admin/files` | 100% | 3/3; file/media flows прошли в Loader, Forms и Media browser/integration scenarios. |
| `presentation/admin/ui` | 100% | 3/3; UI-POL 13/13 и browser/E2E 32/32, включая клавиатуру, responsive states и unsaved changes из объявленного scope. |
| `presentation/admin/content` | 100% | 3/3; Content scope 20/20, live cookie/CSRF and idempotent publication replay. |
| `presentation/admin/forms` | 100% | 3/3; Forms scope 15/15 и live restart recovery. |
| `presentation/admin/router` | 100% | 3/3; route browser flows прошли; свежий Compose smoke подтвердил create/edit disposition и path-only delivery. |
| `presentation/admin/base` | 100% | 3/3; access management, grants, revocation и административные разрешения прошли UI-POL и связанные flows. |
| `presentation/admin/base/notification` | 100% | 3/3; UI-POL-013 subchecks 5/5, SSE authorization/reconnect/empty state/event refresh. |
| `presentation/httpauth` | 100% | 3/3; cookie, CSRF, точный Origin и revocation прошли browser flows. |
| `pkg` | 100% | 3/3; новые executor/image contracts покрыты unit и cross-module tests. |
| `main` | 100% | 7/7 текущих CI checks, full-profile image и свежий Compose gate 1/1: конфигурация, startup, readiness, mTLS executor, Router listener и browser smoke. |

**Исторический результат baseline: 187/187 PASS (100%) на SHA `451df72`.** Он
не является подтверждением всех функций изменённого текущего checkout.

## Ограничения текущей оценки

Core local-storage scope прошёл 11/11 сценарных групп. После изменений Core
PostgreSQL repositories и composition полная product-wide browser/E2E и Compose
приёмка на текущем checkout не повторялась, поэтому общий процент готовности
Website Engine и отсутствие release blockers для всей системы не подтверждены.
Новые product-wide требования требуют актуального input/result scope и свежего
evidence. Failed r253/r254/r258 evidence остаётся диагностикой и не заменяет
исторический r259 результат.

Секреты и QA credentials не сохраняются в репозитории; raw logs лежат в ignored `output/`. Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` оставлены без изменений.

## Feature trees and Shop consolidation

The [hosted disposable sandbox](https://github.com/Zubrium/cdn/actions/runs/53168189635)
passed at `2c534b5`, including two inherited pages, real Prerender, Admin
conflict handling, per-route durable publication outcomes and cleanup.
Lighthouse scores for each route were performance 1.00, accessibility 1.00,
best practices 0.93 and SEO 0.90. The full browser ledger and WEB-038 were not
run by this gate. See the [scenario evidence](../tests/qa/evidence/feature-tree-consolidation.md).

## Branch consolidation verification

At `74878cf`, [Core and modular build](https://github.com/Zubrium/cdn/actions/runs/53171558955)
passed the Go workspace checks, full profile, coverage, builds and image build.
[Native persistence](https://github.com/Zubrium/cdn/actions/runs/53171576178)
passed 6/6 PostgreSQL, SQLite and MariaDB × FS/MinIO combinations, including
the pinned Core race matrix and cleanup. [Compose](https://github.com/Zubrium/cdn/actions/runs/53171572736)
passed deployment and path-only smoke 1/1 each, product browser and Lighthouse
2/2 each, durable per-route outcomes and cleanup. The browser ledger and WEB-038
were not run by Compose. See [verification details](../tests/qa/evidence/branch-consolidation.md).
The separate [full browser rerun](https://github.com/Zubrium/cdn/actions/runs/53172587427)
failed before the ledger and WEB-038. Its setup still imports the obsolete v1
`e2e-page` package, which the current feature importer rejects. Cleanup passed.
The two-route feature-tree browser result does not establish full browser acceptance.

After advancing Core to `3c0865235e89`, CDN now passes and validates the
explicit pinned SQL budget and maps the new telemetry lanes. The final code
at `f4bd09d` passed [workspace/full build](https://github.com/Zubrium/cdn/actions/runs/53175098899),
[OpenSpec](https://github.com/Zubrium/cdn/actions/runs/53175098978),
[native 6/6](https://github.com/Zubrium/cdn/actions/runs/53175102562) and
[Compose](https://github.com/Zubrium/cdn/actions/runs/53175098845), including
cleanup. The full browser gate remains blocked by the obsolete fixture described
above and was not rerun with the final pin.
