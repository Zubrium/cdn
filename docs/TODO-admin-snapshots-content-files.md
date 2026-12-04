# Активные release blockers

Исполняемые продуктовые scenarios и знаменатели находятся в
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и JSON ledgers. Свежие команды,
результаты и ограничения — в [QA report](QA_REPORT.md). Cross-run ledger evidence
подтверждает 145 PASS из 145 (включая live `ROUTER-CAS-001` в r148); r160 на текущем
checkout отдельно подтвердил 30/30 browser/product IDs. Это не закрывает полный
static release sweep и обязательные сценарии, которые ещё отмечены partial/not_run.

## Остаточные задачи

- [ ] **Router target CAS — current-checkout replay.** Unit regression с `-race` проходит, а disposable PostgreSQL `ROUTER-CAS-001` имеет PASS в r148. r160 проверил Router disposition/path, но не CAS acknowledgement-loss race; повторить direct PostgreSQL scenario на текущем checkout и сохранить scoped cleanup evidence. Исторические результаты: [r147](../output/readiness-current-261203-mvp-r120/release-codex-r147-router-cas/) и [r148 CAS evidence](../output/readiness-current-261203-mvp-r120/release-codex-r148-router-cas/).
- [ ] **Retirement concurrency.** Добавить и выполнить сценарии параллельных retire requests с одинаковыми и разными idempotency keys, route-create против retirement tombstone и restart после withdrawal до финального `retired`. Ожидается: один durable job, нет повторного использования page ID, route не появляется после tombstone, содержимое и receipts сохраняются.
- [ ] **Admin browser coverage.** UI-POL-001..013 — отдельный знаменатель 13: сейчас 10 pass, 2 partial, 1 not_run. Закрыть Content dirty navigation (UI-POL-006), disabled/initial/event states notifications (UI-POL-013) и Lighthouse (UI-POL-004). Свежие 30/30 browser/product IDs — [r160](../output/readiness-current-261203-mvp-r120/release-codex-r160-full-e2e/).
- [ ] **Worker production acceptance.** Текущие Website scenarios подтверждают feature ZIP/import, media derivatives и production prerender, но не один общий acceptance-набор worker resource limits, cancellation, retry после restart и точечной cleanup. Зафиксировать отдельные input/result scenarios для Archive, Media и Prerender, проверить их в production profiles на disposable ресурсе и подтвердить отсутствие незавершённых контейнеров/temp files.
- [ ] **Legacy media job format — deployer prerequisite.** Не подключаться к неизвестной рабочей БД/S3. Для чистого MVP bootstrap подтвердить пустое начальное состояние; если целевой deployment содержит durable jobs старого fingerprint, подготовить отдельный изолированный fixture и контролируемое решение по удалению этих jobs до запуска новой версии.

## Уже покрытые области

Website import/prerender/publication, Content locale workflows, Forms/Loader, Router path-only, Core/PostgreSQL Coordinator/cache и module Observability имеют свежие сценарии и manifests, перечисленные в QA report. Повторно открывать их только при регрессии или новом изменении контракта; исторические артефакты не подменяют текущие результаты.
