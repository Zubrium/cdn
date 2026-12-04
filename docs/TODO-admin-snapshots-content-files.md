# Активные release blockers

Исполняемые сценарии и знаменатели находятся в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md)
и JSON-ledgers. Актуальные команды, результаты и ограничения — в [QA report](QA_REPORT.md).

Checkout `readiness-20261123` на HEAD `c5abb17`: r185 прошёл 4/4 disposable
integration gates и 16 сценариев выбранного набора; r186 прошёл OBS-001..010;
r187 прошёл точный `/qa` UI acceptance, LOADER-005 и WEB-038. Последний полный
static baseline r178 — 96/96 gates на `b1a1535`; полный 147-сценарный sweep
текущего checkout не выполнялся.

## Остаточные задачи

- [ ] **Retirement concurrency and recovery.** `WEB-040` same-key race и `WEB-041` different-key race прошли в disposable PostgreSQL/S3 r170; проверены один durable job/receipt/tombstone, conflict для другого ключа, page/route state до launch; [preflight](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/preflight-r170.md), [log](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/website-retirement-integration-r170-attempt3.log), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r170-web041/cleanup-verification-r170.md). Остаются: согласовать authoritative lifecycle page↔route registry для UI-created routes (Router route не содержит `page_id`, текущая связь задана startup config), затем проверить create-vs-tombstone; отдельно подтвердить Coordinator restart после Router withdrawal и до финального `retired`.
- [ ] **Admin browser coverage.** UI-POL-001..013 — отдельный знаменатель 13: 11 pass, 1 partial, 1 not_run. UI-POL-009 проверен заново с точным `/qa` в r187. Остались disabled/initial/event states notifications (UI-POL-013) и Lighthouse (UI-POL-004). Полный r176 E2E suite прошёл UI-POL-006 после Content publication: [Playwright](../output/e2e/codex-r176-full-e2e/playwright.log). Текущий UI-POL-009 evidence: [r187 Playwright](../output/e2e/codex-r187-routerexact/playwright.log), [preflight](../output/readiness-current-261203-mvp-r120/release-codex-r187-routerexact/preflight-r187.md), [cleanup](../output/readiness-current-261203-mvp-r120/release-codex-r187-routerexact/cleanup-verification-r187.md).
- [ ] **Worker production acceptance.** Текущие Website scenarios подтверждают feature ZIP/import, media derivatives и production prerender, но не один общий acceptance-набор worker resource limits, cancellation, retry после restart и точечной cleanup. Зафиксировать отдельные input/result scenarios для Archive, Media и Prerender, проверить их в production profiles на disposable ресурсе и подтвердить отсутствие незавершённых контейнеров/temp files.
- [ ] **Legacy media job format — deployer prerequisite.** Не подключаться к неизвестной рабочей БД/S3. Для чистого MVP bootstrap подтвердить пустое начальное состояние; если целевой deployment содержит durable jobs старого fingerprint, подготовить отдельный изолированный fixture и контролируемое решение по удалению этих jobs до запуска новой версии.

## Уже покрытые области

Наличие актуального PASS определяется конкретным run в [QA report](QA_REPORT.md).
Исторический evidence полезен для диагностики, но не заменяет свежий прогон после
изменения кода, контракта или сценария.
