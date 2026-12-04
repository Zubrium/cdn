# Активные release blockers

Состояние на HEAD `d62f765` в ветке `readiness-20261123`. Последний static sweep прошёл 97/97 gates; при сверке current disposable evidence подтверждено 127/147 product scenarios. Полная готовность не подтверждена. Команды, знаменатели и артефакты — в [QA report](QA_REPORT.md); определения входов и ожидаемых результатов — в [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Остаточные задачи

- [ ] **Зафиксировать lifecycle page↔route.** Для UI-created routes выбрать, создаёт ли `/site` маршрут и привязку к page атомарно или Router route создаётся отдельно и назначение выполняется отдельной операцией. Текущий registry задан startup-конфигурацией. До согласования контракта не менять публичную модель; после решения исполнить WEB-040/041 на disposable PostgreSQL/S3, включая create-vs-tombstone и Coordinator restart после Router withdrawal до `retired`.
- [ ] **Завершить Coordinator/Router recovery.** Исполнить текущие пропуски CC-006, CC-015..022, CC-024, CC-025, CC-029, CC-030, CONC-008 и ROUTER-CAS-001. Ранее выполненные runs на старых HEAD не считаются текущим acceptance.
- [ ] **Завершить Website build acceptance.** Исполнить WEB-031..033 и подтвердить route-specific immutable artifacts, cancellation/restart и CAS для текущего checkout. WEB-030 hydration и WEB-038 full-profile recovery прошли в r189; WEB-038 пережил два process restart.
- [ ] **Завершить Admin browser acceptance.** UI-POL-004: Lighthouse на disposable `/admin/forms`. UI-POL-013: disabled profile, initial empty state и доставка события; проверенный reconnect/no-polling input сам по себе не закрывает полный сценарий. Browser evidence: [r189 Playwright](../output/e2e/codex-r189-fullqa/playwright.log).
- [ ] **Worker production acceptance.** Добавить независимые input/result scenarios для Archive, Media и Prerender: resource limits, cancellation, retry после process restart, cleanup и отказные пути; исполнить в production profiles на disposable PostgreSQL/S3/контейнерах.
- [ ] **Deployment prerequisite для Media jobs.** На отдельном disposable fixture проверить чистый bootstrap и поведение durable job fingerprint. Не подключаться к неизвестной рабочей БД или bucket и не удалять реальные jobs.

## Подтверждённое, не блокирующее повторением

r189 browser suite прошёл 30/30; отдельные LOADER-005, WEB-038, CACHE-009 и FORMS-LIVE-010 прошли. r190 прошёл 4/4 PostgreSQL/S3 integration gates и 16 сценариев. r191 прошёл OBS-001..010. Подробности и cleanup evidence — в [QA report](QA_REPORT.md); повторно отмечать эти сценарии не нужно, пока не меняются их код или контракты.
