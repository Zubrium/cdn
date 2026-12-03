# Активные release blockers

Исполняемые продуктовые scenarios и знаменатели находятся в
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и JSON ledgers. Свежие команды,
результаты и ограничения — в [QA report](QA_REPORT.md). Основной ledger на текущем
checkout имеет 144 PASS из 145: live `ROUTER-CAS-001` заблокирован текущим
лимитом runtime disk; это не закрывает дополнительную browser-приёмку и
гонки, для которых пока нет независимого input/result сценария.

## Остаточные задачи

- [ ] **Router target CAS ambiguity.** Исполняемый `ROUTER-CAS-001` и unit regression добавлены. Unit test с `-race` подтвердил replay committed CAS без перезаписи более нового target; disposable PostgreSQL input/result остался blocked в r147 из-за 3.2 GiB host free space (VM boot достиг 765 MiB). Повторить после появления ≥8 GiB свободного места либо доступного отдельного disposable runner. Текущие детали и scoped cleanup — в [r147 evidence](../output/readiness-current-261203-mvp-r120/release-codex-r147-router-cas/).
- [ ] **Retirement concurrency.** Добавить и выполнить сценарии параллельных retire requests с одинаковыми и разными idempotency keys, route-create против retirement tombstone и restart после withdrawal до финального `retired`. Ожидается: один durable job, нет повторного использования page ID, route не появляется после tombstone, содержимое и receipts сохраняются.
- [ ] **Admin browser coverage.** UI-POL-001..013 — отдельный знаменатель 13: сейчас 2 pass, 3 partial, 8 not_run. Довести все состояния access management (групповые уровни 0/1/2, `can_manage_administrators`, отказ/отзыв) и Admin notifications (SSE включён/отключён, empty/error/retry/reconnect) в реальном браузере, а также закрыть responsive target sizes, ThemeToggle, Lighthouse, form validation, dirty navigation, Media manager, Site editor и submission filters.
- [ ] **Worker production acceptance.** Текущие Website scenarios подтверждают feature ZIP/import, media derivatives и production prerender, но не один общий acceptance-набор worker resource limits, cancellation, retry после restart и точечной cleanup. Зафиксировать отдельные input/result scenarios для Archive, Media и Prerender, проверить их в production profiles на disposable ресурсе и подтвердить отсутствие незавершённых контейнеров/temp files.
- [ ] **Legacy media job format — deployer prerequisite.** Не подключаться к неизвестной рабочей БД/S3. Для чистого MVP bootstrap подтвердить пустое начальное состояние; если целевой deployment содержит durable jobs старого fingerprint, подготовить отдельный изолированный fixture и контролируемое решение по удалению этих jobs до запуска новой версии.

## Уже покрытые области

Website import/prerender/publication, Content locale workflows, Forms/Loader, Router path-only, Core/PostgreSQL Coordinator/cache и module Observability имеют свежие сценарии и manifests, перечисленные в QA report. Повторно открывать их только при регрессии или новом изменении контракта; исторические артефакты не подменяют текущие результаты.
