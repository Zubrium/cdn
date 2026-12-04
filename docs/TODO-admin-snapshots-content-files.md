# Активные release blockers

Исполняемые продуктовые scenarios и знаменатели находятся в
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и JSON ledgers. Свежие команды,
результаты и ограничения — в [QA report](QA_REPORT.md). Cross-run ledger evidence
подтверждает 145 PASS из 146 текущих scenarios; новый `WEB-040` same-key retirement
race пока `not_run`. `ROUTER-CAS-001` прошёл на HEAD `69c2fb0` в r161
с disposable PostgreSQL/S3. r162 подтвердил 66/66 Go test/vet/build и 4/4 Admin
gates на HEAD `69c2fb0`; последующий `ee6beb6` изменил QA/docs и test harness,
не product implementation. r164 прошёл 96/96 static gates, но полный
browser run завершился 29/30; исправленный UI-POL-007 повторно прошёл 1/1 в r165
и r166.
Открытые Admin сценарии, retirement concurrency и worker acceptance остаются внизу.

## Остаточные задачи

- [ ] **Retirement concurrency.** Добавить и выполнить сценарии параллельных retire requests с одинаковыми и разными idempotency keys, route-create против retirement tombstone и restart после withdrawal до финального `retired`. Ожидается: один durable job, нет повторного использования page ID, route не появляется после tombstone, содержимое и receipts сохраняются.
- [ ] **Admin browser coverage.** UI-POL-001..013 — отдельный знаменатель 13: 10 pass, 2 partial, 1 not_run. Закрыть Content dirty navigation (UI-POL-006), disabled/initial/event states notifications (UI-POL-013) и Lighthouse (UI-POL-004). r164 полный browser run нашёл flaky Escape timing; UI-POL-007 синхронизирован по фактическому фокусу и прошёл два targeted replay. Evidence: [r164 failure](../output/e2e/codex-r164-full-release/test-results/UI-POL-007/admin-ui-policy-UI-POL-007-81d81-ls-upload-dialog-and-Escape/), [r165 replay](../output/e2e/codex-r165-uipol007/playwright.log), [r166 replay](../output/e2e/codex-r166-uipol007/playwright.log).
- [ ] **Worker production acceptance.** Текущие Website scenarios подтверждают feature ZIP/import, media derivatives и production prerender, но не один общий acceptance-набор worker resource limits, cancellation, retry после restart и точечной cleanup. Зафиксировать отдельные input/result scenarios для Archive, Media и Prerender, проверить их в production profiles на disposable ресурсе и подтвердить отсутствие незавершённых контейнеров/temp files.
- [ ] **Legacy media job format — deployer prerequisite.** Не подключаться к неизвестной рабочей БД/S3. Для чистого MVP bootstrap подтвердить пустое начальное состояние; если целевой deployment содержит durable jobs старого fingerprint, подготовить отдельный изолированный fixture и контролируемое решение по удалению этих jobs до запуска новой версии.

## Уже покрытые области

Website import/prerender/publication, Content locale workflows, Forms/Loader, Router path-only, Core/PostgreSQL Coordinator/cache и module Observability имеют свежие сценарии и manifests, перечисленные в QA report. Повторно открывать их только при регрессии или новом изменении контракта; исторические артефакты не подменяют текущие результаты.
