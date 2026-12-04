# Активные release blockers

Состояние на 4 декабря 2026 года, ветка `readiness-20261123`. Product acceptance ledger: 147/147 pass; все 21 Go-модуль прошли `test`/`vet`/`build`; main full profile прошёл `test`/`vet`/`build`. Полный release-ready статус не подтверждён: см. конкретные недостающие browser и worker operational сценарии ниже. Команды, знаменатели и evidence находятся в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Остаточные задачи

- [ ] **Завершить UI-POL-013 notifications.** На disposable Admin target проверить отключённый notifications profile, начальный пустой список и обновление списка доставленным SSE event. Уже подтверждены авторизация, `no-store`, reconnect и отсутствие polling fallback. Обновить browser evidence и пересчитать отдельный знаменатель 13 UI-POL сценариев.
- [ ] **Свести остаточную Content acceptance.** Дать независимый input/result и evidence для `CONTENT-WORKSPACE-001..007`, `010` и `012`, затем исполнить незапущенные короткий HTTP `Idempotency-Key` и live dispatch-failure inputs на disposable PostgreSQL/Admin. Уже подтверждены recovery/activation/reset сценарии `008/009/011/013` в r203–r206; не засчитывать unit tests как замену live отказному сценарию.
- [ ] **Зафиксировать operational acceptance workers.** Для Archive, Media и Prerender определить независимые input/result scenarios и знаменатели, затем проверить production profiles: ресурсные лимиты, cancellation, retry после restart, cleanup и отказные пути. Текущие linked functional flows WEB-012, WEB-019, WEB-020/031/032/038 прошли, но это не заменяет отдельные lifecycle проверки каждого worker.
- [ ] **Проверить Media jobs bootstrap только на disposable fixture.** Зафиксировать ожидаемый initial durable job fingerprint и чистое восстановление после restart. Не подключаться к неизвестной рабочей БД или bucket и не удалять реальные jobs.

Не добавлять к TODO завершённые WEB-031..033/040/041, Coordinator recovery, ROUTER-CAS-001, CONC-008, CACHE-009, LOADER-005 и OBS-001..010: для них есть свежие результаты в [QA report](QA_REPORT.md).
