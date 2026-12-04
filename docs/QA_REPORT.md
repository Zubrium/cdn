# QA report — Website Engine MVP

Состояние на 5 декабря 2026 года. Checkout: readiness-20261123, source HEAD `ade5aa28e57ca574db079b44c05c812184f742ab`. Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` остаются незатронутыми.

## Свежие проверки

| Область | Команда / результат | Evidence и границы |
| --- | --- | --- |
| Release/static sweep | r231: 97/97 gates PASS, 0 fail, 0 blocked. Static-only scenario snapshot: 91/148 pass, 54 not_run, 3 blocked; separate exact-run reconciliation resolves those IDs where r227/r229 evidence exists. | [r231 report](../output/test-report-mvp-20261204-r231-static.json); [scenario reconciliation](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json). |
| Go-модули | r231: 21/21 модуль × go test ./..., go vet ./..., go build ./... = 63/63 checks PASS. | [r231 static report](../output/test-report-mvp-20261204-r231-static.json). |
| main, full profile | make test-full, make build-full, full-tag smoke build и go vet -tags=full ./... прошли. | r231 release sweep плюс отдельный full-tag vet из main/. Compose runtime smoke описан ниже отдельно. |
| Admin | r231: typecheck, ESLint, test, build — 4/4 PASS; Vitest 303/303. Embedded static asset manifest rebuilt. | [r231 static report](../output/test-report-mvp-20261204-r231-static.json), [r230 browser log](../output/e2e/mvp-20261204-r230-ui013/playwright.log). |
| Disposable integration r226 | 5/6 gates PASS; единственный BLOCKED — live Observability endpoints отсутствовали в этом прогоне. Website, Core, Core cache reconnect, Coordinator lifecycle, Router CAS прошли. | [r226 integration report](../output/test-report-mvp-20261204-r226-integration.json). |
| Observability r227 | 1/1 gate и 10/10 OBS сценариев PASS на отдельном disposable Collector/OpenObserve stack. | [r227 report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup verification](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| Browser/E2E r229 | 31/31 уникальный ожидаемый browser scenario ID PASS на disposable target; CACHE-009 также прошёл через disposable nginx. | [Playwright log](../output/e2e/mvp-20261204-r229/playwright.log), [cache proxy log](../output/e2e/mvp-20261204-r229/cache-proxy-acceptance.log), [cleanup verification](../output/e2e/mvp-20261204-r229/cleanup-verification.txt). |
| Notifications r230 | UI-POL-013: 3/3 browser tests прошли, включая empty state и обновление после доставленного SSE event; всего 5/5 subchecks. UI-POL-001..013: 13/13. | [r230 Playwright log](../output/e2e/mvp-20261204-r230-ui013/playwright.log), [cleanup verification](../output/e2e/mvp-20261204-r230-ui013/cleanup-verification.txt). |
| Legacy Router cleanup r232 | `ROUTER-DISP-005`: 1/1 PASS на disposable PostgreSQL + MinIO; startup сохранил legacy record, подтверждённая inventory cleanup удалила records, после чего валидный route был создан заново и отдавал исходный файл. | [r232 evidence](../tests/qa/evidence/20261205-r232-router-disp-005.md); локальные run logs в `output/e2e/mvp-20261205-r232-routerdisp-20261205/`. |
| Content workspace and delivery r233–r237 | CONTENT-WORKSPACE-001..013: 13/13 PASS. Disposable PostgreSQL/S3 recovery confirms activation, pre-Start failure, same-run retry, no-target pending preservation and legacy selection cleanup. Additional live dispatch-recovery input: PASS. | [Current Content evidence](../tests/qa/evidence/20261205-content-workspace-current.md); run logs in `output/e2e/mvp-20261205-r233-contentrestart-20261205/`, `r235-contentlegacy-20261205/`, `r237-contentretry-20261205/`. |
| Дополнительные recovery checks | WEB-038 прошёл после двух full-profile process restarts; FORMS-LIVE-010 и LOADER-005 прошли после restart; MEDIA picker arguments/dataInputs flow прошёл. | [r229 recovery log](../output/e2e/mvp-20261204-r229/website-build-recovery-runner.log), [Forms](../output/e2e/mvp-20261204-r229/forms-live-010.log), [Loader](../output/e2e/mvp-20261204-r229/loader-resume.log), [Media browser](../output/e2e/mvp-20261204-r229/playwright.log). |
| Точный union сценариев | 148/148 tracked machine input/result scenarios имеют свежую PASS запись в текущем evidence union r226+r227+r229; дополнительно 13/13 UI-POL прошли r229/r230. | [Построчная сверка 148 ID](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json). Raw reports находятся в локальном output/, который намеренно исключён из Git. |
| Cleanup disposable runs | Точные проекты r227/r229/r230, listeners, сети, volumes и private temp roots отсутствуют после cleanup. | Cleanup verification приложены к каждому run; имена ресурсов и порты перечислены в соответствующих run manifests. |

r231 static report и scenario reconciliation отвечают на разные вопросы: r231 фиксирует результаты одного static run (91/148 scenario status), а reconciliation соединяет успешные exact-ID evidence r226/r227/r229/r230. Три static-only not_run/blocked статуса разрешены отдельными disposable evidence там, где сценарии были исполнены. Старые r198–r221 результаты не используются для оценки текущих 148 сценариев.

## Оценка модулей

Для всех 21 Go-модуля пройдены три команды: go test ./..., go vet ./..., go build ./... (63/63, 100%). Admin отдельно прошёл 4/4 команды: typecheck, test, build, ESLint; Vitest — 303/303. Acceptance readiness ниже считается по указанному независимому input/result знаменателю. Когда отдельного знаменателя нет, это прямо указано; процент Go-проверок не трактуется как полнота продуктового scope.

| Go-модуль / capability | Проверки модуля | Измеренная acceptance readiness | Ограничение |
| --- | ---: | ---: | --- |
| core | 100% (3/3); CORE 100% (1/1) | 100% | CORE owner-scoped durable result прошёл на disposable PostgreSQL. |
| Core Coordinator (внутри core) | 100% (3/3); 31/31 CC | 100% | PostgreSQL concurrency, restart, fencing, cancellation и idempotency прошли в r226. |
| Core cache (внутри core) | 100% (3/3); 9/9 Core CACHE | 100% | LISTEN/pg_notify reconnect прошёл в r226. |
| engines/website | 100% (3/3); 42/42 WEB | 100% | Отдельный operational знаменатель workers не включён в эти 42. |
| engines/content | 100% (3/3); полный Content scope 19/20 | 95% | Formal ledger 5/5; workspace 13/13 и live dispatch recovery прошли. Live Admin short-key replay ещё открыт. |
| engines/forms | 100% (3/3); Forms scope 15/15 | 100% | Схемы, сессии, uploads, expiry, CSV, revocation и restart покрыты текущими тестами. |
| engines/loader | 100% (3/3); 5/5 LOADER | 100% | Включая восстановление multipart upload после restart. |
| engines/router | 100% (3/3); Router acceptance 8/8 | 100% | ROUTER-DISP-005 прошёл точную подтверждаемую очистку на disposable PostgreSQL; после очистки маршрут пересоздан. |
| workers/archive | 100% (3/3); сводный scope 1/4 | 25% | WEB-012 прошёл; 3 operational checks resource limits/cancel-retry/cleanup не пройдены. |
| workers/media | 100% (3/3); сводный scope 4/7 | 57.1% | WEB-019/034/035 и E2E-MEDIA-001 прошли; 3 operational checks не пройдены. |
| workers/prerender | 100% (3/3); сводный scope 5/8 | 62.5% | WEB-020/030/031/032/038 прошли; 3 operational checks не пройдены. |
| presentation/router | 100% (3/3); route/cache scope 14/14 | 100% | Path/CAS, cache checks и disposable legacy cleanup прошли. |
| presentation/admin/sites | 100% (3/3); 2/2 выделенных UI flows | 100% в указанном scope | UI-POL-006 и UI-POL-008 прошли; это не отдельный полный Website UI denominator. |
| presentation/admin/files | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | File flows проверены совместно через Forms, Loader и Media. |
| presentation/admin/ui | 100% (3/3); UI-POL 13/13 | 100% | Responsive, theme, dirty state, keyboard, media и notifications browser scenarios прошли. |
| presentation/admin/content | 100% (3/3); полный Content scope 19/20 | 95% | Adapter принимает и replay-ит короткий ключ в unit test; live Admin/PostgreSQL replay остаётся открытым. |
| presentation/admin/forms | 100% (3/3); Forms scope 15/15 | 100% | UI и API сценарии проверены через disposable E2E. |
| presentation/admin/router | 100% (3/3); 6/6 выделенных route browser flows | 100% в указанном scope | Дополнительно к browser flows, backend legacy cleanup прошёл через подтверждённый disposable reset workflow. |
| presentation/admin/base | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | Authorization покрыта связанной Admin/browser приёмкой. |
| presentation/admin/base/notification | 100% (3/3); 5/5 UI-POL-013 subchecks | 100% | SSE authorization, reconnect, disabled profile, empty state и event refresh прошли. |
| presentation/httpauth | 100% (3/3); отдельного знаменателя нет | 100% проверок модуля; functional % N/A | Browser transport проверен через Presentation flows. |
| pkg | 100% (3/3); отдельного product знаменателя нет | 100% проверок модуля; functional % N/A | Контракты включены в cross-module tests. |
| main | 100% default module checks; full test/build прошли | 100% Go verification | Disposable Compose app startup в r227 завершился prerender sandbox preflight error; deployment path не подтверждён. |

Суммарный system acceptance index на текущем заявленном scope — **176/186 = 94.6%**. Знаменатель складывается из 148 tracked machine scenarios, 13 UI-POL, 13 дополнительных Content workspace scenarios, 2 live Content request/failure inputs, 9 worker operational checks и 1 legacy Router cleanup scenario. Остаются один live Content Admin short-key input и 9 worker operational inputs. Это простой счётчик сценариев, без statement coverage и без веса по критичности. Compose deployment blocker оценивается отдельно и в знаменатель не входит.

## Оставшиеся блокеры

- Content: workspace 13/13 и live dispatch-failure/recovery прошли на текущем checkout; остаётся live Admin/PostgreSQL повтор публикации с HTTP `Idempotency-Key` длиной 1–15 символов. Старые r203–r205 evidence остаются историческими и в показатель не включены.
- Workers: определить и пройти 9 независимых operational inputs — по 3 для Archive, Media и Prerender: явные resource bounds; cancellation/retry после отказа или restart; cleanup/retention без удаления immutable результата.
- Router: ROUTER-DISP-005 прошёл в r232 на отдельном disposable PostgreSQL/MinIO run; исходный startup не удалил legacy target, stale inventory и неправильное подтверждение не изменили записи, подтверждённая очистка завершилась до пересоздания валидного маршрута. Первичный запуск выявил, что macOS `/var/folders/.../T` не bind-mounted в Colima; повторный запуск с run-scoped `TMPDIR` в Docker-shared checkout прошёл. Подробности и cleanup evidence — в r232 evidence.
- Deployment: отдельный disposable Compose запуск приложения в r227 завершился ошибкой prerender sandbox preflight. Live Observability сценарии прошли host-process acceptance, но это не доказывает запуск full-profile контейнера. Host Docker socket не подключать как обход; нужен поддерживаемый изолированный executor boundary.
- Финальный r231 release/static sweep завершился 97/97 gates PASS; отдельный go vet -tags=full ./... из main завершился exit 0.

Система не подтверждена как полностью release-ready или на 100%: 94.6% относится только к явно подсчитанным input/result сценариям; 9 worker operational inputs и отдельный Compose deployment blocker остаются незакрытыми.
