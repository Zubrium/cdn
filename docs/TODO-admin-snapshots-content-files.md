# Активные release blockers

Состояние на 5 декабря 2026 года, ветка readiness-20261123, source base `f17aa42a50d474e112ff4e1d810752bec808a135` плюс проверенные r244 changes. r231 подтвердил 97/97 static gates; exact current machine union — 149/149 PASS (148 ID из reconciliation r231 + CONTENT-006 r241). Browser: 31/31 в r229 и CONTENT-006 в r241; UI-POL r229+r230: 13/13. Router cleanup r232 PASS. Content workspace r233–r237: 13/13 PASS, live dispatch recovery r237 и Admin short-key replay r241 PASS. В r244 прошли WORKER-ARCHIVE-001/002/003 и WORKER-MEDIA-001; полный Website integration selector повторно прошёл все шесть fixtures, main и workers/media прошли свежие Go checks. Общий индекс 181/186 (97.3%). Остались пять worker operational checks и отдельный Compose runtime blocker. Подробности и знаменатели: [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), [Content evidence](../tests/qa/evidence/20261205-content-workspace-current.md), [worker evidence](../tests/qa/evidence/20261205-r244-worker-bounds.md).

## Остаточные задачи

- [ ] **Завершить operational acceptance workers.** Archive прошёл 3/3; Media прошёл WORKER-MEDIA-001, осталось WORKER-MEDIA-002/003; Prerender остаётся 0/3. Осталось пять независимых input/result scenarios; вести их в disposable ресурсах и обновлять знаменатель только по свежему evidence.
- [ ] **Разблокировать поддерживаемый Compose runtime для Prerender.** В disposable r227 Compose app startup завершился ошибкой prerender sandbox preflight. Проверить full-profile app в поддерживаемой изолированной среде с отдельным executor boundary; не подключать host Docker socket.

Обязательные исторические проверки из r198–r221 и r203–r205 сохраняются как справка, но не закрывают current-checkout items без свежего exact input/result evidence. Не использовать рабочие БД, buckets, volumes или данные пользователей.
