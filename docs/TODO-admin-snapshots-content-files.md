# Активные release blockers

Состояние на 5 декабря 2026 года, ветка readiness-20261123, source base HEAD `f0653dfc52f5e9b70833d54ca22e22b26a6839d9` плюс изменения CONTENT-006. r231 подтвердил 97/97 static gates; exact current machine union — 149/149 PASS (148 ID из reconciliation r231 + CONTENT-006 r241). Browser: 31/31 в r229 и CONTENT-006 в r241; UI-POL r229+r230: 13/13. Router cleanup r232 PASS. Content workspace r233–r237: 13/13 PASS, live dispatch recovery r237 и Admin short-key replay r241 PASS; общий индекс 177/186 (95.2%). Остались 9 worker operational checks и отдельный Compose runtime blocker. Подробности и знаменатели: [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md), [Content evidence](../tests/qa/evidence/20261205-content-workspace-current.md).

## Остаточные задачи

- [ ] **Пройти operational acceptance workers.** Исполнить WORKER-ARCHIVE-001..003, WORKER-MEDIA-001..003 и WORKER-PRERENDER-001..003 с явными resource limits, cancellation/retry после отказа или restart, cleanup и сохранением immutable результата. Сейчас 0/9; соответствующие functional flows уже показаны отдельно.
- [ ] **Разблокировать поддерживаемый Compose runtime для Prerender.** В disposable r227 Compose app startup завершился ошибкой prerender sandbox preflight. Проверить full-profile app в поддерживаемой изолированной среде с отдельным executor boundary; не подключать host Docker socket.

Обязательные исторические проверки из r198–r221 и r203–r205 сохраняются как справка, но не закрывают current-checkout items без свежего exact input/result evidence. Не использовать рабочие БД, buckets, volumes или данные пользователей.
