# Активные release blockers

Состояние на 5 декабря 2026 года, ветка readiness-20261123, база source HEAD `ade5aa28e57ca574db079b44c05c812184f742ab`, дополнено evidence текущего sweep. r231 подтвердил 97/97 static gates; exact union текущих machine ledgers r226+r227+r229 — 148/148 PASS. Browser r229: 31/31; UI-POL r229+r230: 13/13. Router cleanup r232 PASS. Content workspace r233–r237: 13/13 PASS, live dispatch recovery PASS; общий индекс 176/186 (94.6%). Полный short-key Admin replay и worker operational checks ещё открыты. Подробности и знаменатели: [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), [Content evidence](../tests/qa/evidence/20261205-content-workspace-current.md).

## Остаточные задачи

- [ ] **Завершить Content live HTTP acceptance.** CONTENT-WORKSPACE-001..013 прошли 13/13; dispatch-failure/recovery прошёл на disposable PostgreSQL/Core/Coordinator в r237. Остался live Admin/PostgreSQL повтор публикации с HTTP `Idempotency-Key` длиной 1–15 символов: adapter fake/unit не засчитываются. Формальный ledger 5/5; полный Content scope 19/20 (95%).
- [ ] **Пройти operational acceptance workers.** Исполнить WORKER-ARCHIVE-001..003, WORKER-MEDIA-001..003 и WORKER-PRERENDER-001..003 с явными resource limits, cancellation/retry после отказа или restart, cleanup и сохранением immutable результата. Сейчас 0/9; соответствующие functional flows уже показаны отдельно.
- [ ] **Разблокировать поддерживаемый Compose runtime для Prerender.** В disposable r227 Compose app startup завершился ошибкой prerender sandbox preflight. Проверить full-profile app в поддерживаемой изолированной среде с отдельным executor boundary; не подключать host Docker socket.

Обязательные исторические проверки из r198–r221 и r203–r205 сохраняются как справка, но не закрывают current-checkout items без свежего exact input/result evidence. Не использовать рабочие БД, buckets, volumes или данные пользователей.
