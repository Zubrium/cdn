# Активные release blockers

Состояние на 4 декабря 2026 года, ветка readiness-20261123, проверяемый source HEAD c856a2e0575ece2445266aaa7de5c5c2fc39c504 плюс незакоммиченные изменения. r231 подтвердил 97/97 static gates (static-only scenario view 91/148); exact union текущих machine ledgers r226+r227+r229 — 148/148 PASS. Browser r229: 31/31 уникальный ID; UI-POL r229+r230: 13/13. Общий измеренный scope — 161/186 (86.6%); детали и знаменатели в [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md) и [scenario evidence](../tests/qa/evidence/20261204-r231-scenario-reconciliation.json).

## Остаточные задачи

- [ ] **Завершить Content workspace и live HTTP acceptance.** Выполнить текущую полную приёмку CONTENT-WORKSPACE-001..013; старые r203–r205 pass не засчитывать. Отдельно проверить HTTP Idempotency-Key длиной 1–15 символов и live dispatch-failure/recovery input на disposable PostgreSQL/Admin. Формальный Content ledger 5/5 пройден; полный расширенный scope сейчас 5/20 (25%).
- [ ] **Пройти operational acceptance workers.** Исполнить WORKER-ARCHIVE-001..003, WORKER-MEDIA-001..003 и WORKER-PRERENDER-001..003 с явными resource limits, cancellation/retry после отказа или restart, cleanup и сохранением immutable результата. Сейчас 0/9; соответствующие functional flows уже показаны отдельно.
- [ ] **Повторить ROUTER-DISP-005 на disposable PostgreSQL.** Точечно засеять legacy core-file target без disposition, подтвердить, что обычный startup его не удаляет, а контролируемая очистка удаляет только целевую запись и оставляет валидный route/file. r198 результат исторический, в текущий процент не включён.
- [ ] **Разблокировать поддерживаемый Compose runtime для Prerender.** В disposable r227 Compose app startup завершился ошибкой prerender sandbox preflight. Проверить full-profile app в поддерживаемой изолированной среде с отдельным executor boundary; не подключать host Docker socket.

Обязательные исторические проверки из r198–r221 и r203–r205 сохраняются как справка, но не закрывают current-checkout items без свежего exact input/result evidence. Не использовать рабочие БД, buckets, volumes или данные пользователей.
