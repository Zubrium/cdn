# QA report — Website Engine MVP

Состояние на 4 декабря 2026 года. Checkout: ветка readiness-20261123, source HEAD до этого изменения — 1a12bfc0f4ad09b682043f2070f1d05a5b7ab0b4. Release sweep r223 проверял текущее рабочее дерево после implementation, QA docs и ledger status corrections. Пользовательские .claude/ и .idea/LanguageServersSettings.xml не включались в QA и не менялись.

## Свежие проверки

| Область | Команда / результат | Evidence и границы |
| --- | --- | --- |
| Release/static sweep | bash tests/qa/run-release-checks.sh --report-prefix output/test-report-mvp-20261204-r223-static — exit 0; **97/97 gates PASS**, 0 fail, 0 blocked. Включены архитектурный lint, Go test/vet/build и профили, frontend checks, ledgers и unified QA. | [r223 static report](../output/test-report-mvp-20261204-r223-static.json). Report содержит 91/148 сценариев PASS, 54 not_run, 3 blocked; это static-only result без интеграционных запусков. |
| Все Go-модули | Основной Makefile отдельно проходит test/vet/build для 19 модулей; дополнительно из presentation/httpauth/ и presentation/admin/base/notification/ выполнены go test ./..., go vet ./..., go build ./.... Итого **21/21 модуль, 63/63 module-command checks PASS**. | Основной sweep: [r223 static report](../output/test-report-mvp-20261204-r223-static.json). Два вложенных модуля явно проверены после обнаружения, что их нет в MODULES Makefile. |
| main, full profile | test-full и build-full из release sweep прошли; отдельно go vet -tags=full ./... из main/ прошёл. Обычный main test/vet/build также входит в 21 module checks. | 3/3 full-profile checks PASS; команды выполнены на текущем checkout. |
| Admin | pnpm --dir frontend typecheck, lint, test, build — PASS; **303/303 теста**. Production Vite build обновил embedded pkg/static/dist/index.html на актуальный asset hash. | Выполнено внутри release sweep r222. |
| Disposable integration | r221: **100/101 gates PASS**, 0 fail, 1 blocked. Scenario result: 114/148 PASS, 31 not_run, 3 blocked. | [r221 integration report](../output/test-report-integration-mvp-20261204-r221-full.json), [full log](../output/e2e/mvp-20261204-r221-full/full-ci-integration.log). OBS live endpoint gate был blocked из-за отсутствующих Collector/OpenObserve inputs. |
| Website integration | WEB-012, 018–022, 031–033, 040–042 и другие declared Website inputs прошли на disposable PostgreSQL/S3; WEB-019 дополнительно проверен с одинаковым JSON Pointer и разными profiles в arguments/dataInputs. | [r221 integration report](../output/test-report-integration-mvp-20261204-r221-full.json), [WEB-019 log](../output/e2e/mvp-20261204-r220-web019/website-integration.log). |
| Browser/E2E | Playwright **31/31 PASS** на r216 disposable target. UI-POL-001..012 прошли; UI-POL-013 частичен: authorized SSE, reconnect, disabled profile и отсутствие polling проверены; initial empty state и delivered-event refresh не проверены. | [Playwright log](../output/e2e/mvp-20261204-r216/playwright.log), [Lighthouse](../output/e2e/mvp-20261204-r216/lighthouse-ui-pol-004.json). |
| Сводная acceptance | По точному union текущих r221 integration scenario IDs и r216 browser/E2E evidence: **132/148 (89.19%) PASS**, 13 not_run, 3 blocked, 0 fail. | [Scenario-by-scenario reconciliation](../output/readiness-20261204-mvp-r221/reconciled-scenarios-r221.json). Not_run: 12 Coordinator IDs и ROUTER-CAS-001. Blocked: OBS-006, OBS-008, CACHE-009. |
| r221 cleanup | Удалены только containers/network проекта r221; оба сервиса были tmpfs, named volumes не существовали. Run ports, project labels и private QA files проверены после cleanup. | [Cleanup verification](../output/readiness-20261204-mvp-r221/cleanup-verification-r221.md). |

Static report и сводная acceptance отвечают на разные вопросы: первая показывает сценарии, исполненные static-only run r222; union добавляет только exact-ID evidence disposable integration r221 и browser run r216. Исторические результаты r198–r202 не использованы для текущего union.

## Оценка модулей

Процент acceptance считается как текущие PASS / явный независимый знаменатель. Сценарии not_run и blocked остаются в знаменателе. Go quality — отдельная метрика: каждый из 21 workspace Go-модуля прошёл test/vet/build (3/3). Для модулей без собственного acceptance знаменателя не выдаю фиктивный функциональный процент; показываю связанные flows и отмечаю отсутствие знаменателя. Таблица включает 21 Go-модуль и две отдельные runtime-capability Core.

| Модуль | Go checks | Функциональная готовность по acceptance | Ограничение |
| --- | ---: | ---: | --- |
| core | 100% (3/3) | 100% (CORE-001: 1/1) | Проверен durable owner-scoped task result на disposable PostgreSQL. |
| Core Coordinator | входит в core | **61.3% (19/31 CC)** | 12 текущих not_run: CC-006, CC-015..022, CC-024, CC-025, CC-030. |
| Core cache | входит в core | **93.3% (14/15)** | CACHE-009 blocked: свежего disposable proxy/browser запуска не было. |
| engines/website | 100% (3/3) | **100% (42/42 WEB)** | Отдельная эксплуатационная приёмка worker resource limits/retry/cleanup в эти 42 сценария не входит. |
| engines/content | 100% (3/3) | **100% formal ledger (5/5)** | Это только формальный JSON ledger. Расширенные CONTENT-WORKSPACE, короткий HTTP idempotency key и live dispatch-failure inputs остаются незавершёнными. |
| engines/forms | 100% (3/3) | **100% (15/15 linked)** | Schema/session/upload/expiry/export/restart и browser flows прошли. |
| engines/loader | 100% (3/3) | **100% (5/5)** | Включая restart recovery upload. |
| engines/router | 100% (3/3) | **66.7% (2/3 Router core ledger)** | ROUTER-CAS-001 not_run; path-only HTTP/E2E flows прошли отдельно. |
| workers/archive | 100% (3/3) | **100% linked flow (1/1)** | WEB-012 прошёл; самостоятельный denominator для resource limits, cancellation, retry и cleanup не установлен. |
| workers/media | 100% (3/3) | **100% linked flows (2/2)** | WEB-019 и E2E-MEDIA-001 прошли; worker operational denominator отсутствует. |
| workers/prerender | 100% (3/3) | **100% linked flows (4/4)** | WEB-020/031/032/038 прошли; worker operational denominator отсутствует. |
| presentation/router | 100% (3/3) | **100% path flows (6/6)** | CACHE-009 proxy/cache acceptance остаётся blocked; CAS покрывается отдельным Router ledger. |
| presentation/admin/sites | 100% (3/3) | N/A — входит в Website ledger | Собственный независимый scenario denominator не задан. |
| presentation/admin/files | 100% (3/3) | N/A — linked Loader/Forms flows прошли | Собственного ledger нет. |
| presentation/admin/ui | 100% (3/3) | **92.3% (UI-POL: 12/13)** | UI-POL-013 частичен: 3/5 browser subchecks подтверждены. |
| presentation/admin/content | 100% (3/3) | **100% formal Content ledger (5/5)** | Расширенный Content workspace scope остаётся открытым. |
| presentation/admin/forms | 100% (3/3) | **100% linked Forms flows (15/15)** | Отдельного adapter-only знаменателя нет. |
| presentation/admin/router | 100% (3/3) | **100% tested UI/path flows** | Router CAS recovery всё ещё not_run в текущем integration run. |
| presentation/admin/base | 100% (3/3) | N/A — собственного acceptance ledger нет | Auth flows проверяются в связанных browser/API scenarios. |
| presentation/admin/base/notification | 100% (3/3) | **60% проверки UI-POL-013 (3/5)** | Не проверены начальный empty state и refresh после SSE delivery. |
| presentation/httpauth | 100% (3/3) | N/A — собственного acceptance ledger нет | Отдельно проверены все три Go-команды; поведение используется через Presentation. |
| pkg | 100% (3/3) | N/A — контрактный пакет | Проверен через cross-module contract/acceptance; собственного product denominator нет. |
| main | 100% default + full profile | N/A — composition root | Full test/vet/build прошли; фактическое end-to-end состояние ограничено acceptance модулей выше. |

Content formal 100% и linked worker flows 100% не означают полной готовности этих областей. Их расширенные scope items пока не имеют полного свежего numerator/denominator. В workspace 21 Go-модуль, все прошли 63/63 модульные команды; кроме того, main full-profile test/vet/build прошли.

## Блокеры release readiness

- 12 Coordinator integration сценариев и ROUTER-CAS-001 не запускались в свежем integration run.
- CACHE-009 требует отдельного disposable proxy/browser run.
- OBS-006 и OBS-008 требуют отдельного live Collector/OpenObserve stack и run-scoped credentials/endpoints.
- UI-POL-013 требует initial empty-state и delivered-event refresh browser inputs.
- Расширенный Content workspace acceptance, короткий HTTP idempotency key и live dispatch-failure input не пройдены в текущем цикле.
- Archive/Media/Prerender worker operational acceptance ещё без согласованного независимого знаменателя и сценариев.

Измеренный общий acceptance index равен **89.2% (132/148)**, но не включает незаданный worker operational scope и весь расширенный Content workspace. Поэтому система пока не подтверждена как release-ready или 100% готовая. Актуальные блокеры и сценарии ведутся в [общем TODO](TODO-admin-snapshots-content-files.md), [Observability TODO](TODO-observability.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
