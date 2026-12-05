# Observability — статус приёмки

OBS contract: [SPEC-observability](../spec/observability/SPEC-observability.md). Current disposable observability integration r227 passed 10/10 scenarios and 1/1 integration gate: [report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). Admin notification SSE is tracked separately: UI-POL-013 passed 5/5 subchecks in r229+r230.

## Активная задача

- [ ] **Подтвердить full-profile deployment через Compose.** Gate: 0/1 PASS. Диагностический r253 стартовал PostgreSQL и Moto, выполнил Moto bucket initialization, собрал product image и подтвердил Docker API+mTLS из product container. Приложение завершилось до readiness из-за ошибочного disposable config: `prerender.staging_directory` указывал на путь, который не совпадал с Compose mount target. [Диагностика](../tests/qa/evidence/20261205-r253-compose-not-passed.md), [cleanup](../output/e2e/r249-live-20261205/r253-compose-cleanup-verification.txt). Этот запуск не является PASS и не показывает дефект product config.
- Перед повтором нужен свежий disposable Engine и минимум **14 GiB свободного места**. Проверить отсутствие `/var/lib/zubrium`; подготовить его и `/var/lib/zubrium/prerender` с UID/GID 1000, mode 0700. Compose должен монтировать source `/var/lib/zubrium` в target `/var/lib/zubrium`, а runtime config должен указывать `prerender.staging_directory: /var/lib/zubrium/prerender`.
- После подготовки выполнить `--check-config`, полный Compose startup, проверить sandbox preflight, `/healthz`, readiness и один public Router listener, затем снять и проверить точный cleanup evidence. Не использовать host Docker socket и не трогать существующие Colima profiles.

OBS-001..010 и UI-POL-013 остаются пройденными в своих знаменателях; они не закрывают отдельный production deployment gate. Знаменатель и общий статус приведены в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
