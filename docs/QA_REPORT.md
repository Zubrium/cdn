# QA report — Website Engine MVP

Состояние: 3 декабря 2026 года, checkout `dde2b3f3eb622d0ccd14a843692f24ef218e7557`, ветка `readiness-20261123`; рабочее дерево содержит изменения пользователя. Общий acceptance denominator — **145: 145 PASS, 0 fail/blocked** по текущим межзапусковым evidence; `ROUTER-CAS-001` прошёл live PostgreSQL replay в r148. Website Engine ещё не release-ready: отдельный Admin UI acceptance набор не завершён, retirement race и полный worker lifecycle acceptance требуют независимой приёмки. Итоговый release gate для текущей редакции документа ещё должен быть выполнен; 100% всей системы не заявляется.

## Сводка сценариев

14 JSON-ledgers содержат 145 независимых input/result scenarios. После live `ROUTER-CAS-001` в r148 все 145 имеют PASS evidence; система в целом не считается готовой, пока отдельные Admin UI, retirement concurrency и worker acceptance не закрыты.

| Группа | Знаменатель | Pass | Evidence |
| --- | ---: | ---: | --- |
| Website | 39 | 39 | Unit/contract gates и [r148 disposable Website integration](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/website-integration-r148.log); direct integration ledger 39/39. |
| Core Coordinator | 31 | 31 | 10 unit + 21 disposable PostgreSQL scenario в [r139](../output/readiness-current-261203-mvp-r120/integration-codex-r139-core/scenario-results.json). |
| Browser E2E IDs | 8 | 8 | [r148 manifest](../output/e2e/codex-r148-browser6/scenario-results.json) и [Playwright/Go log](../output/e2e/codex-r148-browser6/playwright.log). Четыре Forms live-сценария и DESIGN-008 учитываются в своих группах. |
| Forms, включая четыре live browser-сценария | 15 | 15 | 11 Forms scenarios плюс FORMS-LIVE-007..010; r148 full-profile flow, limits, expiry, revocation и restart; [Playwright/Go log](../output/e2e/codex-r148-browser6/playwright.log), [restart recovery](../output/e2e/codex-r148-browser6/forms-live-010.log). |
| Observability | 10 | 10 | Live OTLP/OpenObserve gate повторён в r148: [integration log](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/observability-integration-r148-rerun.log) и [cleanup verification](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/observability-cleanup-verification-r148.md). |
| Cache and Router cache | 15 | 15 | Unit/contract suite; `CACHE-015` reconnect/`pg_notify` on disposable PostgreSQL r139; `CACHE-009` proxy E2E r148 ([log](../output/e2e/codex-r148-browser6/cache-proxy-acceptance.log)). |
| Concurrency | 12 | 12 | Unit/race gates and direct PostgreSQL `CONC-008` in r139. |
| Content | 5 | 5 | Unit/contract and browser publication/media checks; r148 `CONTENT-005` ([log](../output/e2e/codex-r148-browser6/playwright.log)). |
| Loader | 5 | 5 | Contract/unit plus multipart resume and restart in [r148](../output/e2e/codex-r148-browser6/loader-resume.log). |
| Core | 1 | 1 | Disposable PostgreSQL r139. |
| Design tokens | 1 | 1 | `DESIGN-008` входит в domain denominator и прошёл full-profile publication/runtime E2E r148 ([log](../output/e2e/codex-r148-browser6/playwright.log)). |
| Router path-only | 2 | 2 | Race-enabled path/collision checks plus r145 browser `E2E-ROUTER-PATH-003..006`. |
| Router CAS recovery | 1 | 1 | `ROUTER-CAS-001` прошёл в r148: committed CAS acknowledgement loss, competing target CAS, repository reconstruction и replay сохранили target revision 3. [Scenario result](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/scenario-results.json), [integration log](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/router-cas-integration-final.log). |
| **Итого** | **145** | **145** | Все 145 независимых ledger IDs имеют PASS evidence. Статический release sweep r147 исторический; свежий полный release sweep для текущих документов остаётся отдельной проверкой. |

`r143` выполнен на disposable PostgreSQL/MinIO и закрыл 9 ранее отсутствовавших Website integrations (`WEB-012`, `WEB-018..022`, `WEB-031..033`) и `CORE-001`; exact markers доступны в [manifest](../output/readiness-current-261203-mvp-r120/release-codex-r143/scenario-results.json), [Website log](../output/readiness-current-261203-mvp-r120/release-codex-r143/website-integration.log) и [Core log](../output/readiness-current-261203-mvp-r120/release-codex-r143/core-integration.log). `r139` прошёл 24 exact Core/PostgreSQL mappings: 21 Coordinator, `CORE-001`, `CACHE-015`, `CONC-008`.

`r148` выполнил 19/19 direct product/browser acceptance mappings и 4/4 supplemental checks (`E2E-DESIGN-001/002`, `E2E-FORMS-001`, `E2E-ROUTER-006`); [manifest](../output/e2e/codex-r148-browser6/scenario-results.json), [Playwright/Go log](../output/e2e/codex-r148-browser6/playwright.log). Disposable browser6 resources удалены и проверены в [cleanup evidence](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/browser6-cleanup-verification.md). Disposable resources r144/r145 удалены и проверены; точные имена, порты, volumes и private paths перечислены в [preflight](../output/readiness-current-261203-mvp-r120/observability-codex-r144-obs-product/preflight.md) и [cleanup verification](../output/readiness-current-261203-mvp-r120/observability-codex-r144-obs-product/cleanup-verification.md). Предсуществующий r121 QA stack оставлен здоровым; Vitasil, неизвестные БД/buckets/volumes и пользовательские данные не затрагивались.

## Дополнительная Admin browser-приёмка

UI-POL-001..013 — отдельный, не включённый в 145 ledger denominator. Сейчас: **2 pass, 3 partial, 8 not_run**. Полный responsive target-size audit, ThemeToggle, Lighthouse, form validation, уход с dirty state на разных страницах, Media manager, Site editor, submission filters, access management и notifications ещё не подтверждены browser evidence. Точные входы и результаты находятся в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Release gates

Последний подтверждённый статический sweep — r147: **94/94 gates PASS**, 0 fail/blocked. Он предшествует r148 integration/browser reruns и документационным обновлениям; повторить release gates после завершения документации. Это включает 63/63 Go commands для 21 модулей workspace, Admin typecheck/test/ESLint, новую Router CAS unit regression, все ledger validators и QA gates. Точные логи — [r147 gate logs](../output/readiness-current-261203-mvp-r120/release-codex-r147-router-cas/gate-logs-rerun), machine report — [r147 report](../output/readiness-current-261203-mvp-r120/release-codex-r147-router-cas/report-rerun.json). Static invocation наблюдал 90/145 scenarios, 51 `not_run`, 4 `blocked`: OBS-006, OBS-008, CACHE-009 из-за отсутствующих в этом invocation disposable endpoints и ROUTER-CAS-001 из-за невозможности безопасно поднять runtime при 3.2 GiB свободного места. Первые три имеют отдельные live evidence r139/r144/r145; ROUTER-CAS-001 остаётся blocked. Старый [r146 combined manifest](../output/readiness-current-261203-mvp-r120/release-codex-r146/combined-scenario-results.json) разрешает прежние 144 IDs, новый ID в нём отсутствует.

Дополнительно в `main/` отдельно прошли `go test -tags=full ./...`, `go vet -tags=full ./...`, `go build -tags=full ./...` с нулевым exit status: [test](../output/readiness-current-261203-mvp-r120/release-codex-r146/main-full-test.log), [vet](../output/readiness-current-261203-mvp-r120/release-codex-r146/main-full-vet.log), [build](../output/readiness-current-261203-mvp-r120/release-codex-r146/main-full-build.log). Admin production bundle построен в disposable `/private/tmp/website-qa-colima-codex-r121-vz041/e2e-tmp/admin-build-codex-r146/dist` (59 files); SHA-256 по всем путям совпадает с текущим `pkg/static/dist`. Путь до сборки отсутствовал, пользовательский embedded output не перезаписывался. Лог: [Admin build](../output/readiness-current-261203-mvp-r120/release-codex-r146/admin-production-build.log).

## Оставшиеся blockers

- **Retirement concurrency:** не закрыта конкуренция retire requests/route creation с durable tombstone и restart между withdrawal и финальным состоянием.
- **Admin UI:** отдельные UI-POL сценарии ещё не завершены; ссылки на группы выше.
- **Workers:** требуется отдельный общий acceptance для Archive/Media/Prerender worker resource limits, cancellation, retry после restart и точечной cleanup.
- **Deployment legacy state:** к неизвестной рабочей БД не подключались. Перед чистым bootstrap необходимо установить, есть ли durable Media jobs старого fingerprint; миграция не проверена и не должна производиться на неизвестных данных.

Детальный список задач поддерживается в [TODO](TODO-admin-snapshots-content-files.md); observability product wiring/browser acceptance закрыты и описаны в [Observability evidence](../output/readiness-current-261203-mvp-r120/observability-codex-r144-obs-product/observability-product-evidence.md).
