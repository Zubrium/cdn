# QA report — Website Engine MVP

Состояние на 5 декабря 2026 года. Checkout: readiness-20261123, source base HEAD `42026a8f8b1fe05a623d57944d98ff7d54d08f54` плюс проверенные r243 acceptance/evidence изменения. Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` остаются незатронутыми.

## Свежие проверки

| Область | Команда / результат | Evidence и границы |
| --- | --- | --- |
| Release/static sweep | r231: 97/97 gates PASS, 0 fail, 0 blocked. Static-only scenario snapshot: 91/148 pass, 54 not_run, 3 blocked; separate exact-run reconciliation resolves those IDs where r227/r229 evidence exists. | [r231 report](../output/test-report-mvp-20261204-r231-static.json); [scenario reconciliation](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json). |
| Go-модули | r231: 21/21 модуль × go test ./..., go vet ./..., go build ./... = 63/63 checks PASS. | [r231 static report](../output/test-report-mvp-20261204-r231-static.json). |
| main, full profile | make test-full, make build-full, full-tag smoke build и go vet -tags=full ./... прошли. | r231 release sweep плюс отдельный full-tag vet из main/. Compose runtime smoke описан ниже отдельно. |
| Admin | r231: typecheck, ESLint, test, build — 4/4 PASS; Vitest 303/303. Embedded static asset manifest rebuilt. | [r231 static report](../output/test-report-mvp-20261204-r231-static.json), [r230 browser log](../output/e2e/mvp-20261204-r230-ui013/playwright.log). |
| Disposable integration r226 | 5/6 gates PASS; единственный BLOCKED — live Observability endpoints отсутствовали в этом прогоне. Website, Core, Core cache reconnect, Coordinator lifecycle, Router CAS прошли. | [r226 integration report](../output/test-report-mvp-20261204-r226-integration.json). |
| Observability r227 | 1/1 gate и 10/10 OBS сценариев PASS на отдельном disposable Collector/OpenObserve stack. | [r227 report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup verification](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| Browser/E2E r229+r241 | 32/32 уникальных browser scenario IDs имеют PASS evidence: 31 в r229 плюс CONTENT-006 в r241; CACHE-009 также прошёл через disposable nginx. | [r229 Playwright](../output/e2e/mvp-20261204-r229/playwright.log), [r229 cache proxy](../output/e2e/mvp-20261204-r229/cache-proxy-acceptance.log), [r241 Playwright](../output/e2e/r241-contentshort-20261205/playwright.log). |
| Notifications r230 | UI-POL-013: 3/3 browser tests прошли, включая empty state и обновление после доставленного SSE event; всего 5/5 subchecks. UI-POL-001..013: 13/13. | [r230 Playwright log](../output/e2e/mvp-20261204-r230-ui013/playwright.log), [cleanup verification](../output/e2e/mvp-20261204-r230-ui013/cleanup-verification.txt). |
| Legacy Router cleanup r232 | `ROUTER-DISP-005`: 1/1 PASS на disposable PostgreSQL + MinIO; startup сохранил legacy record, подтверждённая inventory cleanup удалила records, после чего валидный route был создан заново и отдавал исходный файл. | [r232 evidence](../tests/qa/evidence/20261205-r232-router-disp-005.md); локальные run logs в `output/e2e/mvp-20261205-r232-routerdisp-20261205/`. |
| Content workspace and delivery r233–r237 | CONTENT-WORKSPACE-001..013: 13/13 PASS. Disposable PostgreSQL/S3 recovery confirms activation, pre-Start failure, same-run retry, no-target pending preservation and legacy selection cleanup. Additional live dispatch-recovery input: PASS. | [Current Content evidence](../tests/qa/evidence/20261205-content-workspace-current.md); run logs in `output/e2e/mvp-20261205-r233-contentrestart-20261205/`, `r235-contentlegacy-20261205/`, `r237-contentretry-20261205/`. |
| Content short-key HTTP r241 | CONTENT-006: live Admin/PostgreSQL publication replay with one-character `Idempotency-Key`, one revision advance, and exactly one successful durable publication workflow: PASS. The same run repeated LOADER-005 and WEB-038 successfully. | [Run evidence](../tests/qa/evidence/20261205-r241-content-shortkey.md); [Playwright](../output/e2e/r241-contentshort-20261205/playwright.log), [target identity](../output/e2e/r241-contentshort-20261205/verify-target.log), [cleanup](../output/e2e/r241-contentshort-20261205/cleanup-verification.txt). |
| Worker operational r243 | `tests/qa/run-website-red.sh integration`: all six registered Website fixtures and their exact expected WEB subtests PASS. `WORKER-ARCHIVE-001` passed exact bounds and one-over rejection; `WORKER-ARCHIVE-002` passed cancellation plus durable task lease recovery with the same task identity and exactly two writes. WEB-019 passed after making its cancellation gate deterministic. | [r243 evidence](../tests/qa/evidence/20261205-r243-worker-operational.md), [Archive boundary/recovery](../output/e2e/r243-workerops-20261205/archive-limits-recovery.log), [Archive repeat](../output/e2e/r243-workerops-20261205/archive-limits-recovery-repeat.log), [Media targeted](../output/e2e/r243-workerops-20261205/media-targeted-deterministic.log), [full integration](../output/e2e/r243-workerops-20261205/website-red-integration-deterministic.log), [cleanup verification](../output/e2e/r243-workerops-20261205/cleanup-verification.txt). |
| Дополнительные recovery checks | WEB-038 прошёл после двух full-profile process restarts; FORMS-LIVE-010 и LOADER-005 прошли после restart; MEDIA picker arguments/dataInputs flow прошёл. | [r229 recovery log](../output/e2e/mvp-20261204-r229/website-build-recovery-runner.log), [Forms](../output/e2e/mvp-20261204-r229/forms-live-010.log), [Loader](../output/e2e/mvp-20261204-r229/loader-resume.log), [Media browser](../output/e2e/mvp-20261204-r229/playwright.log). |
| Точный union сценариев | 149/149 tracked machine input/result IDs имеют PASS evidence: 148 ID из r231 reconciliation плюс CONTENT-006 r241; дополнительно UI-POL 13/13, Content workspace 13/13, dispatch recovery 1/1, worker operational 2/9 и legacy Router cleanup 1/1. Общий индекс — 179/186. | [Построчная сверка исходных 148 ID](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json), [CONTENT-006](../tests/qa/evidence/20261205-r241-content-shortkey.md), [workers r243](../tests/qa/evidence/20261205-r243-worker-operational.md). Raw reports находятся в локальном output/, который намеренно исключён из Git. |
| Cleanup disposable runs | Точные containers/network/volumes/listeners, env/config/wrapper и runner temp r243 отсутствуют после cleanup; независимая проверка подтверждена. Шесть pre-existing observability containers остались. | [r243 cleanup](../output/e2e/r243-workerops-20261205/cleanup-verification.txt); прежние проекты r227/r229/r230/r241 проверены по их run manifests. |

r231 static report и scenario reconciliation отвечают на разные вопросы: r231 фиксирует результаты одного static run (91/148 scenario status), а reconciliation соединяет успешные exact-ID evidence r226/r227/r229/r230 для 148 ID. Новый CONTENT-006 проверен отдельным live run r241. Старые r198–r221 результаты не используются для оценки текущих 149 сценариев.

## Оценка модулей

Для всех 21 Go-модуля пройдены три команды: go test ./..., go vet ./..., go build ./... (63/63, 100%). Admin отдельно прошёл 4/4 команды: typecheck, test, build, ESLint; Vitest — 303/303. Acceptance readiness ниже считается по указанному независимому input/result знаменателю. Когда отдельного знаменателя нет, это прямо указано; процент Go-проверок не трактуется как полнота продуктового scope.

| Go-модуль / capability | Проверки модуля | Измеренная acceptance readiness | Ограничение |
| --- | ---: | ---: | --- |
| core | 100% (3/3); CORE 100% (1/1) | 100% | CORE owner-scoped durable result прошёл на disposable PostgreSQL. |
| Core Coordinator (внутри core) | 100% (3/3); 31/31 CC | 100% | PostgreSQL concurrency, restart, fencing, cancellation и idempotency прошли в r226. |
| Core cache (внутри core) | 100% (3/3); 9/9 Core CACHE | 100% | LISTEN/pg_notify reconnect прошёл в r226. |
| engines/website | 100% (3/3); 42/42 WEB | 100% | Отдельный operational знаменатель workers не включён в эти 42. |
| engines/content | 100% (3/3); полный Content scope 20/20 | 100% | Formal 5/5, workspace 13/13, live dispatch recovery и Admin/PostgreSQL short-key replay прошли. |
| engines/forms | 100% (3/3); Forms scope 15/15 | 100% | Схемы, сессии, uploads, expiry, CSV, revocation и restart покрыты текущими тестами. |
| engines/loader | 100% (3/3); 5/5 LOADER | 100% | Включая восстановление multipart upload после restart. |
| engines/router | 100% (3/3); Router acceptance 8/8 | 100% | ROUTER-DISP-005 прошёл точную подтверждаемую очистку на disposable PostgreSQL; после очистки маршрут пересоздан. |
| workers/archive | 100% (3/3); сводный scope 3/4 | 75% | WEB-012 и WORKER-ARCHIVE-001/002 прошли; operational cleanup/retention WORKER-ARCHIVE-003 не пройден. |
| workers/media | 100% (3/3); сводный scope 4/7 | 57.1% | WEB-019/034/035 и E2E-MEDIA-001 прошли; 3 operational checks не пройдены. |
| workers/prerender | 100% (3/3); сводный scope 5/8 | 62.5% | WEB-020/030/031/032/038 прошли; 3 operational checks не пройдены. |
| presentation/router | 100% (3/3); route/cache scope 14/14 | 100% | Path/CAS, cache checks и disposable legacy cleanup прошли. |
| presentation/admin/sites | 100% (3/3); 2/2 выделенных UI flows | 100% в указанном scope | UI-POL-006 и UI-POL-008 прошли; это не отдельный полный Website UI denominator. |
| presentation/admin/files | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | File flows проверены совместно через Forms, Loader и Media. |
| presentation/admin/ui | 100% (3/3); UI-POL 13/13 | 100% | Responsive, theme, dirty state, keyboard, media и notifications browser scenarios прошли. |
| presentation/admin/content | 100% (3/3); полный Content scope 20/20 | 100% | Live cookie/CSRF Admin/PostgreSQL replay с однократным durable workflow прошёл CONTENT-006 в r241. |
| presentation/admin/forms | 100% (3/3); Forms scope 15/15 | 100% | UI и API сценарии проверены через disposable E2E. |
| presentation/admin/router | 100% (3/3); 6/6 выделенных route browser flows | 100% в указанном scope | Дополнительно к browser flows, backend legacy cleanup прошёл через подтверждённый disposable reset workflow. |
| presentation/admin/base | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | Authorization покрыта связанной Admin/browser приёмкой. |
| presentation/admin/base/notification | 100% (3/3); 5/5 UI-POL-013 subchecks | 100% | SSE authorization, reconnect, disabled profile, empty state и event refresh прошли. |
| presentation/httpauth | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | Browser transport проверен через Presentation flows. |
| pkg | 100% (3/3); отдельного product знаменателя нет | 100% проверок модуля; functional % N/A | Контракты включены в cross-module tests. |
| main | 100% default module checks; full test/build прошли | 100% Go verification | Disposable Compose app startup в r227 завершился prerender sandbox preflight error; deployment path не подтверждён. |

Суммарный system acceptance index на текущем заявленном scope — **179/186 = 96.2%**. Знаменатель складывается из 149 tracked machine scenarios (включая CONTENT-006), 13 UI-POL, 13 дополнительных Content workspace scenarios, 1 live Content dispatch-recovery input, 9 worker operational checks и 1 legacy Router cleanup scenario. Пройдены 2/9 worker operational inputs; остаются 7. Это простой счётчик сценариев, без statement coverage и без веса по критичности. Compose deployment blocker оценивается отдельно и в знаменатель не входит.

## Оставшиеся блокеры

- Content: formal 5/5, workspace 13/13, dispatch-failure/recovery и live Admin/PostgreSQL short-key replay прошли. CONTENT-006 r241 проверил cookie/CSRF, однократный revision advance, один успешный durable workflow и отсутствие отложенного дубля. Старые r203–r205 evidence остаются историческими и в показатель не включены.
- Workers: пройдены WORKER-ARCHIVE-001/002; остаются 7/9 operational inputs: Archive cleanup/retention 1, Media 3, Prerender 3. WEB-019 cancellation fixture стабилизирован и прошёл, но это не подменяет отдельные Media operational acceptance IDs.
- Router: ROUTER-DISP-005 прошёл в r232 на отдельном disposable PostgreSQL/MinIO run; исходный startup не удалил legacy target, stale inventory и неправильное подтверждение не изменили записи, подтверждённая очистка завершилась до пересоздания валидного маршрута. Первичный запуск выявил, что macOS `/var/folders/.../T` не bind-mounted в Colima; повторный запуск с run-scoped `TMPDIR` в Docker-shared checkout прошёл. Подробности и cleanup evidence — в r232 evidence.
- Deployment: отдельный disposable Compose запуск приложения в r227 завершился ошибкой prerender sandbox preflight. Live Observability сценарии прошли host-process acceptance, но это не доказывает запуск full-profile контейнера. Host Docker socket не подключать как обход; нужен поддерживаемый изолированный executor boundary.
- Финальный r231 release/static sweep завершился 97/97 gates PASS; отдельный go vet -tags=full ./... из main завершился exit 0.

Система не подтверждена как полностью release-ready или на 100%: 96.2% относится только к явно подсчитанным input/result сценариям; 7 worker operational inputs и отдельный Compose deployment blocker остаются незакрытыми.
