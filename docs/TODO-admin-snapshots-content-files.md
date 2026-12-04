# Активные release blockers

Исполняемые продуктовые scenarios и знаменатели находятся в
[acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и JSON ledgers. Свежие команды,
результаты и ограничения — в [QA report](QA_REPORT.md). Acceptance ledger содержит
Сохранённые evidence содержат PASS для 147/147 scenarios, но не в одном текущем запуске.
Свежий r178 static runner на checkout `b1a1535` наблюдал 90/147 PASS, 54 `not_run`,
3 `blocked`; implementation coverage составила 144/144 исполняемых сценариев. `WEB-022`,
`WEB-040` и `WEB-041` прошли на текущем checkout в r170
([log](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/website-retirement-integration-r170-attempt3.log)).
Полный sweep всех 147 IDs на текущем checkout не выполнялся. r178 прошёл 96/96 static gates
и `main` full profile — 3/3; [machine report и logs](../output/readiness-current-261203-mvp-r120/release-codex-r178-static/).
Полный browser run r176 прошёл 30/30, включая UI-POL-006. `ROUTER-CAS-001` прошёл
на HEAD `69c2fb0` в r161 с disposable PostgreSQL/S3; UI-POL-007 прошёл targeted replay
в r165/r166.

Остаются Admin browser gaps, retirement concurrency cases и worker acceptance.

## Остаточные задачи

- [ ] **Retirement concurrency and recovery.** `WEB-040` same-key race и `WEB-041` different-key race прошли в disposable PostgreSQL/S3 r170; проверены один durable job/receipt/tombstone, conflict для другого ключа, page/route state до launch; [preflight](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/preflight-r170.md), [log](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/website-retirement-integration-r170-attempt3.log), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/cleanup-verification-r170.md). Остаются: согласовать authoritative lifecycle page↔route registry для UI-created routes (Router route не содержит `page_id`, текущая связь задана startup config), затем проверить create-vs-tombstone; отдельно подтвердить Coordinator restart после Router withdrawal и до финального `retired`.
- [ ] **Admin browser coverage.** UI-POL-001..013 — отдельный знаменатель 13: 11 pass, 1 partial, 1 not_run. Остались disabled/initial/event states notifications (UI-POL-013) и Lighthouse (UI-POL-004). Полный r176 E2E suite прошёл UI-POL-006 после Content publication, включая dirty Forms/Content/Site navigation и сохранение незаписанного Content draft: [Playwright](../output/e2e/codex-r176-full-e2e/playwright.log), [preflight](../output/readiness-current-261203-mvp-r120/release-codex-r176-full-e2e/preflight-r176.md), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r176-full-e2e/cleanup-verification-r176.md). UI-POL-007 прошёл targeted replay в r165/r166 после фикса Escape timing: [r165](../output/e2e/codex-r165-uipol007/playwright.log), [r166](../output/e2e/codex-r166-uipol007/playwright.log).
- [ ] **Worker production acceptance.** Текущие Website scenarios подтверждают feature ZIP/import, media derivatives и production prerender, но не один общий acceptance-набор worker resource limits, cancellation, retry после restart и точечной cleanup. Зафиксировать отдельные input/result scenarios для Archive, Media и Prerender, проверить их в production profiles на disposable ресурсе и подтвердить отсутствие незавершённых контейнеров/temp files.
- [ ] **Legacy media job format — deployer prerequisite.** Не подключаться к неизвестной рабочей БД/S3. Для чистого MVP bootstrap подтвердить пустое начальное состояние; если целевой deployment содержит durable jobs старого fingerprint, подготовить отдельный изолированный fixture и контролируемое решение по удалению этих jobs до запуска новой версии.

## Уже покрытые области

Website import/prerender/publication, Content locale workflows, Forms/Loader, Router path-only, Core/PostgreSQL Coordinator/cache и module Observability имеют свежие сценарии и manifests, перечисленные в QA report. Повторно открывать их только при регрессии или новом изменении контракта; исторические артефакты не подменяют текущие результаты.
