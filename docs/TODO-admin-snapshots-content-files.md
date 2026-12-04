# Активные release blockers

Состояние на 4 декабря 2026 года, ветка `readiness-20261123`. Свежий r223 static/release sweep: **97/97 gates PASS**, 0 fail/blocked. Сводный r221+r216 scenario union: **132/148 PASS (89.2%)**, 13 not_run, 3 blocked, 0 fail. Свежий full disposable integration run r221: 100/101 gates PASS, 0 fail, 1 blocked. Подробные команды и источники каждого ID — в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Остаточные задачи

- [ ] **Завершить UI-POL-013 notifications.** r216 подтвердил authorized SSE, `no-store`, reconnect, disabled profile и отсутствие polling. Проверить начальный empty state и обновление списка доставленным SSE event; затем повторить browser run на disposable target и обновить знаменатель UI-POL-001..013.
- [ ] **Завершить Content workspace acceptance.** Отдельно выполнить недостающие `CONTENT-WORKSPACE-001..007`, `010`, `012` на текущем checkout; проверить короткий HTTP `Idempotency-Key` и live dispatch-failure input на disposable PostgreSQL/Admin. Formal Content ledger 5/5 пройден, но он не покрывает этот расширенный scope. Результаты r203–r206 не переносить в текущий status без повторного evidence.
- [ ] **Повторить незапущенные Coordinator сценарии на fresh disposable PostgreSQL.** r221 прошли 19/31 `CC`; остаются `CC-006`, `CC-015..022`, `CC-024`, `CC-025`, `CC-030` (12 not_run). Не запускать на уже мигрированных QA DB: тесты сами отклоняют такие базы как не fresh.
- [ ] **Повторить Router CAS acceptance.** `ROUTER-CAS-001` not_run в r221; предыдущий r201 результат не засчитывать для текущего release status.
- [ ] **Запустить CACHE-009 на текущем checkout.** Свежий r221 suite его блокирует: нужен отдельный E2E с disposable nginx перед Router/Admin и собственным cache namespace. Проверить все `no-store`, `Vary`, SSE, Forms и Admin случаи.
- [ ] **Разблокировать OBS-006 и OBS-008.** r221 не получил `OBS_TEST_OTEL_ENDPOINT`, `OBS_TEST_OTEL_FAILURE_ENDPOINT`, `OBS_TEST_OQ_SEARCH_URL`, `OBS_TEST_OQ_AUTH`; поэтому 2 live scenarios blocked. Поднять отдельный disposable Collector/OpenObserve stack, задать run-scoped endpoints/credentials и повторить оба сценария.
- [ ] **Зафиксировать operational acceptance workers.** Для Archive, Media и Prerender определить независимые input/result denominators и проверить production profiles: resource limits, cancellation, retry после restart, cleanup и отказные пути. Связанные функциональные flows прошли, но отдельного operational знаменателя пока нет.
- [ ] **Проверить Media initial fingerprint/recovery.** Добавить explicit fresh-bootstrap scenario для durable Media job identity и recovery после restart. WEB-019 подтвердил schema-scoped разные профили на disposable PostgreSQL/S3, но это отдельный сценарий.

Не отмечать release готовым, пока 13 not_run и 3 blocked не получили свежие результаты, а worker operational scenarios не будут определены и пройдены. Рабочие БД, buckets, volumes и пользовательские данные для этих проверок не использовать.
