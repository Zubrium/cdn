# QA report — Website Engine MVP

Состояние проверок на 4 декабря 2026 года. Checkout: `readiness-20261123`, исходный HEAD `1341d086dbd8247daa37305052ea0ad3e6b33caa`; проверялось текущее рабочее дерево с изменениями, которые входят в этот выпуск. Отчёт и матрица обновлены после прогонов. Продуктовый acceptance ledger пройден полностью, но всю систему ещё нельзя считать готовой к release: browser-приёмка уведомлений частична, а для worker operational controls не задан и не пройден отдельный знаменатель.

## Результаты проверок

| Область | Команда и результат | Evidence и ограничения |
| --- | --- | --- |
| Go-модули и Admin static CI | `python3 tests/qa/run-test-suite.py ci --with-build`: **97/97 gates PASS**, 0 fail, 0 blocked. Включены `go test ./...`, `go vet ./...`, `go build ./...` отдельно во всех 21 Go-модулях; Admin typecheck, 303 теста, build и ESLint прошли. | [Машинный static report](../output/test-report.json). Только этот static run отмечает 90/147 сценариев pass, 54 not_run и 3 blocked; три внешних сценария закрыты свежими disposable runs ниже. |
| Main, full profile | From `main/`: `go test -tags=full ./...`, `go vet -tags=full ./...`, `go build -tags=full ./...`: 3/3 PASS. | [test](../output/readiness-20261204-mvp-r188-static/full-profile-r203/go-test-full.log), [vet](../output/readiness-20261204-mvp-r188-static/full-profile-r203/go-vet-full.log), [build](../output/readiness-20261204-mvp-r188-static/full-profile-r203/go-build-full.log). |
| Browser/E2E | `bash tests/qa/run-website-router-e2e.sh`: 31/31 Playwright checks PASS; Lighthouse UI-POL-004: Accessibility 1, Best Practices 1, SEO 1, no failed audits. Additional current-checkout gates: LOADER-005, WEB-038 after two process restarts, CACHE-009, FORMS-LIVE-010. | [Playwright](../output/e2e/codex-r198-fullqa/playwright.log), [Lighthouse](../output/e2e/codex-r198-fullqa/lighthouse-ui-pol-004.json), [target identity](../output/e2e/codex-r198-fullqa/verify-target.log), [cleanup](../output/readiness-20261204-mvp-r188-static/cleanup-verification-r198.md). UI-POL-013 still lacks disabled-profile, initial-empty-state and event-delivery inputs. |
| PostgreSQL/S3 integration r200 | 4/4 gates PASS; 21 product scenarios PASS, including WEB-031..033, WEB-040/041, Core task-result scope and Coordinator lifecycle. | [Preflight](../output/readiness-20261204-mvp-r188-static/integration-preflight-r200.md), [report](../output/readiness-20261204-mvp-r188-static/integration-report-r200.json), [logs](../output/readiness-20261204-mvp-r188-static/integration-logs-r200/), [cleanup](../output/readiness-20261204-mvp-r188-static/cleanup-verification-r200.md). |
| Coordinator/PostgreSQL and Router CAS r201 | Disposable PostgreSQL Coordinator scenarios CC-006, CC-015..022, CC-024/025/029/030 and CONC-008 passed; ROUTER-CAS-001 passed. 15 additional product scenarios. | [Coordinator log](../output/readiness-20261204-mvp-r188-static/r201/coordinator-postgres.log), [Router CAS log](../output/readiness-20261204-mvp-r188-static/r201/router-cas.log), [preflight](../output/readiness-20261204-mvp-r188-static/integration-preflight-r201.md), [cleanup](../output/readiness-20261204-mvp-r188-static/cleanup-verification-r201.md). |
| Content delivery and legacy cleanup r203–r206 | Separate disposable PostgreSQL/S3 runs passed lost-ack/restart/concurrent publication delivery (r203), persisted-intent activation drain (r204), and targeted legacy snapshot-selection reset (r205). `go test -race -count=20 ./internal/composition -run 'TestPublicationDelivery|TestConcurrentPublicationDelivery'` passed in r206. An initial attempt to run both DB fixtures sequentially on one database hit the expected shared `en-US` fixture revision conflict; activation was then rerun and passed on a new database. | [r203 publication](../output/readiness-20261204-mvp-r188-static/r203-contentpub/content-publication-restart.log), [r204 activation](../output/readiness-20261204-mvp-r188-static/r204-contentact/publication-activation-drain.log), [r205 reset](../output/readiness-20261204-mvp-r188-static/r205-contentreset/content-legacy-reset.log), [r206 race](../output/readiness-20261204-mvp-r188-static/content-publication-race-r206.log), [cleanup evidence](../output/readiness-20261204-mvp-r188-static/r204-contentact/cleanup-verification-r204.md). |
| Observability r202 | `python3 tests/qa/run-test-suite.py ci --integration --only obs-integration --report output/readiness-20261204-mvp-r188-static/observability-r202/obs-integration-report.json`: 1/1 gate and OBS-001..010 10/10 PASS; live OpenObserve queries confirmed correlated logs/traces/metrics and outage/recovery. | [Preflight](../output/readiness-20261204-mvp-r188-static/observability-preflight-r202.md), [report](../output/readiness-20261204-mvp-r188-static/observability-r202/obs-integration-report.json), [log](../output/readiness-20261204-mvp-r188-static/observability-r202/obs-integration.log), [cleanup](../output/readiness-20261204-mvp-r188-static/observability-r202/cleanup-verification-r202.md). |

Disposable runs использовали отдельный Docker context `colima-codex-r153-uipol`, уникальные run IDs, отдельные credentials, PostgreSQL/S3/OpenObserve tmpfs и loopback-порты. После каждого disposable run проверены соответствующие контейнеры, сети, listener-порты и приватные run-файлы; в r202 удалены только два image digest, загруженные этим run. r203–r205 использовали отдельные базы; после выявленного конфликта общей тестовой фикстуры второй Content сценарий прошёл в r204 на новой БД. Заранее существовавший anonymous volume сохранён. Vitasil stack и пользовательские данные не затрагивались.

## Знаменатели и готовность модулей

Product acceptance ledger содержит 147 независимых input/result scenarios. Дедупликация по ID из свежего static run, r198 browser, r200 PostgreSQL/S3, r201 Coordinator/Router CAS и r202 Observability даёт **147/147 pass (100%)**, 0 fail, 0 not_run, 0 blocked. [Сводка с источником каждого ID](../output/readiness-20261204-mvp-r188-static/reconciled-scenarios-r202.json). Static report отдельно остаётся static-only и не является сводным отчётом по disposable runs.

Проценты ниже показывают полные pass независимых сценариев в указанном знаменателе. Все 21 Go-модуль также прошли собственные `test`, `vet`, `build` gates (100% проверок сборки и качества). Worker-функции включены в Website acceptance, но для их production resource limits/cancellation/retry/cleanup пока нет отдельного согласованного знаменателя, поэтому их operational readiness не следует выводить из этих 100%.

| Модуль / область | Pass / denominator | Готовность по acceptance | Примечание |
| --- | ---: | ---: | --- |
| Core persistence | 1/1 | 100% | CORE-001: owner-scoped durable task result на disposable PostgreSQL. |
| Coordinator | 31/31 | 100% | Включает concurrency/fencing, retries, cancellation, restart/recovery и workflow lifecycle. |
| Core cache | 15/15 | 100% | Включая LISTEN/pg_notify reconnect и proxy/cache policy. |
| Website Engine | 41/41 | 100% | Включая настоящие feature ZIP, prerender, tokens, route-specific artifacts, fan-out и retirement. |
| Content Engine | 5/5 formal ledger | 100% formal ledger | Дополнительно прошли CONTENT-WORKSPACE-008/009/011/013 в r203–r206. Остальные workspace inputs ещё требуют evidence reconciliation; HTTP short idempotency key и live dispatch-failure inputs остаются незапущенными. 100% здесь относится только к пяти сценариям формального ledger. |
| Forms Engine | 15/15 | 100% | Schema/session/upload/expiry/export/restart сценарии; browser E2E пройден. |
| Loader Engine | 5/5 | 100% | LOADER-005 также прошёл после restart на disposable стеке. |
| Router Engine | 3/3 | 100% | Включая path-only semantics, disposition и committed CAS recovery; E2E/UI связки прошли. |
| Design token runtime | 1/1 | 100% | DESIGN-008; отдельно прошли E2E-DESIGN-001/002 и Lighthouse. |
| Product E2E ledger | 8/8 | 100% | Публикация, locale, retirement, Router и Media. |
| Concurrency | 12/12 | 100% | Включая независимые worker pools и recovery. |
| Observability | 10/10 | 100% | Включая live OTLP/OpenObserve и outage recovery. |
| Admin browser policy | 12/13 | **92.3%** | UI-POL-013 частичен; UI-POL-009 повторно покрыт сценарием E2E-ROUTER-006 в r198. |
| Workers: Archive | WEB-012 1/1 linked | 100% functional flow | Импорт совместимого feature ZIP прошёл; отдельный operational denominator не определён. |
| Workers: Media | WEB-019 + E2E-MEDIA-001 | 100% linked flows | Производная и выбор media прошли; отдельные worker resource/retry/cancel/cleanup inputs не собраны в denominator. |
| Workers: Prerender | WEB-020/031/032/038 | 100% linked flows | Реальный prerender, immutable artifacts, CAS/hydration и recovery после restart прошли; отдельный operational denominator остаётся незафиксированным. |
| `main` composition / full profile | 3/3 full-profile checks | 100% | `test`, `vet`, `build` с `-tags=full`; profile также использован в disposable E2E. |
| `pkg` contracts / static distribution | 3/3 Go checks | 100% | Полный acceptance покрывается cross-module ledgers; отдельного product scenario set у пакета нет. |
| Presentation API adapters | 3/3 Go checks на каждый Go-модуль | 100% package checks | Поведение подтверждено linked Admin/Router/Forms/Loader acceptance. Веб-политика Admin отдельно оценена выше. |

В workspace 21 Go-модуль: каждый прошёл `go test ./...`, `go vet ./...` и `go build ./...` (21/21 модуль, 63/63 package gates). Это процент прохождения обязательных package checks, не оценка полноты продуктовых сценариев отдельного пакета. Для пакетов без собственного acceptance знаменателя продуктовая готовность отдельно не измерялась; поведение учитывается в соответствующем cross-module ledger.

UI-POL-001..013 — отдельный browser denominator 13: 12 полностью пройдены, UI-POL-013 частичен. Проверены authorized SSE, `no-store`, reconnect и отсутствие polling fallback; не проверены disabled notification profile, начальная пустая загрузка и refresh при доставке события. Отдельно Lighthouse на текущем disposable `/admin/forms` дал оценки 1/1/1 без failed audits.

## Оставшиеся blockers

- Закрыть UI-POL-013 тремя недостающими inputs: disabled profile, initial empty state и delivered-event refresh; повторить browser run на disposable target.
- Задать явный независимый знаменатель и пройти production lifecycle для Archive/Media/Prerender: resource limits, cancellation, retry после restart, cleanup и отказные пути в разрешённых production profiles.
- До deployment проверить чистый bootstrap и durable Media job fingerprint только на выделенном disposable fixture; рабочие БД/buckets не обследовались и не очищались.

Поэтому текущая система имеет 100% по product ledger и Go static/full-profile gates, но release readiness целиком не подтверждена. Текущие активные пункты: [TODO](TODO-admin-snapshots-content-files.md), [Observability TODO](TODO-observability.md), входы/результаты — в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
