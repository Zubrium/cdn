# Активные release blockers

Состояние на 5 декабря 2026 года, branch `readiness-20261123`. Для текущего checkout пройдены все 66 Go-команд (21 модуль × `test/vet/build`, плюс 3 команды main с `-tags=full`), Admin — 4/4 команд; Website integration r252 — 6/6 fixtures; browser/E2E r251 — 32/32 уникальных IDs. Объявленный функциональный acceptance scope — 186/186 PASS. Система не release-ready, пока не закрыт отдельный обязательный Compose deployment gate (0/1). Подробности и точные знаменатели: [QA report](QA_REPORT.md), [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Остаточные задачи

- [ ] **Завершить full-profile Compose acceptance.** r253 не засчитывается: приложение завершилось до readiness, поскольку тестовая конфигурация указала staging path вне Compose mount target. Product image собрался, PostgreSQL/Moto были healthy, а Docker API+mTLS работал из product image. [r253 diagnostic](../tests/qa/evidence/20261205-r253-compose-not-passed.md).
- [ ] Перед новым прогоном получить ≥14 GiB свободного места и создать свежий disposable Engine. На нём проверить отсутствие `/var/lib/zubrium`; монтировать host path `/var/lib/zubrium` в тот же container path и настроить `prerender.staging_directory: /var/lib/zubrium/prerender`. Проверить staging ownership UID/GID 1000 и mode 0700.
- [ ] На этой конфигурации выполнить `--check-config`, полный Compose startup, sandbox preflight, health/readiness, единственный public Router listener и Router smoke. Удалять только ресурсы нового run; сохранить preflight и cleanup manifests.

Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` не входят в работу и не должны попадать в commit. Старые acceptance результаты не закрывают новый deployment gate.
