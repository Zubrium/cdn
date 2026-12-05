# QA report — Website Engine MVP

Состояние на 5 декабря 2026 года, branch `readiness-20261123`, checkout `c10491c89d0a89d5da99c6d87807bae28e0f3508`. Все результаты ниже относятся к этому checkout. Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` в проверках и staged changes не участвуют.

## Итог

- Объявленный функциональный input/result scope: **186/186 PASS**. Это счётчик сценариев, не покрытие кода и не гарантия релизной готовности.
- Отдельный обязательный deployment gate full-profile Compose: **0/1 PASS, blocked**. r253 нашёл ошибку в одноразовой QA-конфигурации staging path; приложение не дошло до readiness. Новый корректный smoke ещё не выполнен.
- С учётом deployment gate проверено 186 из 187 объявленных пунктов (**99,5% простого счётчика**). Поскольку непроверенный пункт блокирует запуск production profile, система **не считается release-ready**.
- После точечной очистки r254 disposable ресурсов свободно 11 GiB. Повторный fresh-profile запуск требует **не менее 14 GiB** до создания среды, чтобы покрыть сборку sandbox image и Compose image/build нагрузку, сохранив установленный минимум 4 GiB.

## Проверки текущего checkout

| Область | Команда / результат | Evidence и ограничения |
| --- | --- | --- |
| Go modules | В каталоге каждого из 21 модулей: `go test ./...`, `go vet ./...`, `go build ./...` — 63/63 PASS. В `main/` те же команды с `-tags=full` — ещё 3/3 PASS. Всего 66/66. Использован Go 1.26.4. | [Сводка и логи](../output/e2e/r249-live-20261205/go-modules-r249-go126-auto/summary.tsv). |
| Admin | Из `frontend/`: `pnpm --filter @website-engine/admin typecheck`, `test`, `build`, `pnpm lint` — 4/4 PASS; Vitest 303/303. | [Сводка](../output/e2e/r249-live-20261205/admin-checks-r249/summary.txt), логи рядом. |
| Website integration r252 | `tests/qa/run-website-red.sh integration` — exit 0, 6/6 зарегистрированных fixtures PASS. Включает Archive 3/3, Media 3/3, Prerender 3/3, Content, retirement и publication fan-out. | [Run log](../output/e2e/r249-live-20261205/r252-website-red-integration.log), [preflight](../output/e2e/r249-live-20261205/r252-integration-preflight-manifest.txt), [cleanup](../output/e2e/r249-live-20261205/r252-integration-cleanup-verification.txt). |
| Browser/E2E r251 | `tests/qa/run-website-router-e2e.sh` — 32/32 уникальных Playwright IDs PASS. Дополнительно: WEB-038 после двух process restarts, LOADER-005, CACHE-009 через disposable nginx и FORMS-LIVE-010 после restart. | [Playwright](../output/e2e/r251-e2e-20261205/playwright.log), [WEB-038](../output/e2e/r251-e2e-20261205/website-build-recovery-runner.log), [Loader](../output/e2e/r251-e2e-20261205/loader-resume.log), [cache proxy](../output/e2e/r251-e2e-20261205/cache-proxy-acceptance.log), [Forms](../output/e2e/r251-e2e-20261205/forms-live-010.log), [cleanup](../output/e2e/r251-e2e-20261205/cleanup-verification.txt). |
| Observability scenarios | r227 disposable Collector/OpenObserve stack: 1/1 integration gate и OBS 10/10 PASS. Это подтверждает observability contract, но само по себе не подтверждает Compose startup приложения. | [Report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). |
| Acceptance union | 149/149 tracked machine IDs, UI-POL 13/13, Content workspace 13/13, dispatch recovery 1/1, workers 9/9, Router cleanup 1/1; всего 186/186 в объявленном функциональном scope. | [Scenario reconciliation](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json), [Content](../tests/qa/evidence/20261205-content-workspace-current.md), [workers](../tests/qa/evidence/20261205-r248-prerender-operational.md), [Router](../tests/qa/evidence/20261205-r232-router-disp-005.md). Идентификаторы пересекающихся наборов не суммируются повторно. |
| Full-profile Compose r253 | Compose config прошёл `config --quiet`, product image собрался, PostgreSQL/Moto стали healthy, Moto init завершился с exit 0. Приложение завершилось с кодом 1 до readiness; deployment gate не пройден. | [Диагностика и точные пути](../tests/qa/evidence/20261205-r253-compose-not-passed.md), [startup](../output/e2e/r249-live-20261205/r253-compose-startup.log), [preflight manifest](../output/e2e/r249-live-20261205/r253-compose-preflight-manifest.txt). Не засчитывать как PASS. |
| Cleanup r253 | Точный Compose project, named volume, network, VM paths, task-created profile/context, SSH relay и run roots удалены и проверены. | [Cleanup verification](../output/e2e/r249-live-20261205/r253-compose-cleanup-verification.txt). Существующие Colima profiles и cache сохранены. |
| Full-profile Compose preparation r254 | `docker compose config --quiet` и независимая проверка JSON прошли: уникальные loopback ports и точный `/var/lib/zubrium` mount. Собран реальный Prerender image (`sha256:a8781ca8…`); mTLS Docker API `/version` проверен из VM и контейнера UID 1000. Compose `up`, product image, readiness и Router smoke не запускались: после подготовки осталось 6.6 GiB, недостаточно для безопасной сборки/подъёма при минимуме 4 GiB. **Не PASS.** | [Non-pass evidence](../output/e2e/r254-compose-20261205/status-not-passed.md), [config check](../output/e2e/r254-compose-20261205/compose-config-check.txt), [image build](../output/e2e/r254-compose-20261205/prerender-image-build.log), [mTLS](../output/e2e/r254-compose-20261205/tls-docker-api-check.txt). |
| Cleanup r254 | Точный профиль/context и private run root удалены. Compose resources не создавались; evidence сохранено. | [Cleanup verification](../output/e2e/r254-compose-20261205/cleanup-verification.txt). Shared Colima cache и существующие profiles не затрагивались. |

## Оценка модулей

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
| `workers/prerender` | 95% | 3/3; operational 3/3, bounded render/retry/CAS прошли. Снижение — полный production composition smoke не подтверждён корректным запуском. |
| `presentation/router` | 100% | 3/3; path/cache/CAS scope 14/14; public listener и file delivery проверены в disposable E2E. |
| `presentation/admin/sites` | 95% | 3/3; 2/2 выделенных flows прошли; оценка ограничена размером отдельного UI знаменателя. |
| `presentation/admin/files` | 90% | 3/3; file flows проверены совместно с Loader, Forms и Media, собственного полного browser знаменателя нет. |
| `presentation/admin/ui` | 95% | 3/3; UI-POL 13/13 и 32/32 browser IDs; оставлен резерв на неполноту отдельного production accessibility denominator. |
| `presentation/admin/content` | 100% | 3/3; Content scope 20/20, live cookie/CSRF and idempotent publication replay. |
| `presentation/admin/forms` | 100% | 3/3; Forms scope 15/15 и live restart recovery. |
| `presentation/admin/router` | 95% | 3/3; шесть выделенных route browser flows и disposable cleanup прошли; оценка отражает ограниченный UI denominator. |
| `presentation/admin/base` | 90% | 3/3; access management и grants покрыты UI-POL-012/связанными flows, отдельного полного знаменателя нет. |
| `presentation/admin/base/notification` | 100% | 3/3; UI-POL-013 subchecks 5/5, SSE authorization/reconnect/empty state/event refresh. |
| `presentation/httpauth` | 95% | 3/3; cookie, CSRF, Origin и revocation проверены browser flows; самостоятельный denominator не выделен. |
| `pkg` | 100% | 3/3; новые executor/image contracts покрыты unit и cross-module tests. |
| `main` | 80% | 6/6 Go checks; r254 подтвердил полный Prerender image build, Compose interpolation и mTLS Docker API из контейнера UID 1000. Production readiness остаётся непроверенной: r253 остановился до healthz из-за ошибочного disposable staging path, а r254 не запускал Compose app из-за дискового порога; gate 0/1. |

**Оценка системы по объявленному функциональному scope с deployment gate: 99,5% (186/187). Release-ready: нет.** Это простой счётчик, а не среднее модульных процентов. Один обязательный full-profile deployment gate остаётся 0/1 и блокирует выпуск, несмотря на 186/186 функциональных сценариев и 66/66 Go checks.

## Оставшиеся обязательные действия

1. Повторить full-profile Compose smoke в новой disposable среде после увеличения свободного места до не менее 14 GiB. Перед созданием staging проверить отсутствие `/var/lib/zubrium` на свежем VM. r254 уже подтвердил совместимые staging/mount пути и mTLS, но не закрывает startup gate.
2. Создать `/var/lib/zubrium` и `/var/lib/zubrium/prerender` с UID/GID 1000 и mode 0700; host source, Compose container destination и `prerender.staging_directory` должны соответствовать друг другу (`/var/lib/zubrium` и `/var/lib/zubrium/prerender`).
3. Проверить `--check-config`, старт приложения, `/healthz`, readiness, один публичный Router listener и sandbox preflight. Снять независимое cleanup evidence. Только после этого закрывать deployment gate.

Исторические r198–r248 результаты остаются источниками для сценариев, повторённых в текущем scope, но не заменяют текущие checkout команды. Секреты и QA credentials не сохраняются в репозитории; raw logs лежат в ignored `output/`.
