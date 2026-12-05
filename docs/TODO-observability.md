# Observability — статус приёмки

OBS contract: [SPEC-observability](../spec/observability/SPEC-observability.md). Current disposable observability integration r227 passed 10/10 scenarios and 1/1 integration gate: [report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). Admin notification SSE is tracked separately: UI-POL-013 passed 5/5 subchecks in r229+r230.

## Активная задача

- [ ] **Подтвердить full-profile deployment через Compose.** Gate: 0/1 PASS. r253 выявил ошибку одноразового staging config. r254 подтвердил Compose interpolation с точными портами/mount path, собрал pinned Prerender image и прошёл mTLS Docker API `/version` из контейнера UID 1000, но из-за дискового порога остановился до Compose `up`; app readiness не проверен. [r254 non-pass](../output/e2e/r254-compose-20261205/status-not-passed.md), [cleanup](../output/e2e/r254-compose-20261205/cleanup-verification.txt). Это не PASS и не свидетельствует о дефекте product config.
- Перед свежим повтором нужен минимум **14 GiB свободного места**: sandbox image build занял около 3.4 GiB, а предыдущий Compose build/pull около 4 GiB. Проверить отсутствие `/var/lib/zubrium`; подготовить его и `/var/lib/zubrium/prerender` с UID/GID 1000, mode 0700. Compose должен монтировать source `/var/lib/zubrium` в target `/var/lib/zubrium`, а runtime config должен указывать `prerender.staging_directory: /var/lib/zubrium/prerender`.
- После подготовки выполнить `--check-config`, полный Compose startup, проверить sandbox preflight, `/healthz`, readiness и один public Router listener, затем снять и проверить точный cleanup evidence. Не использовать host Docker socket и не трогать существующие Colima profiles.

OBS-001..010 и UI-POL-013 остаются пройденными в своих знаменателях; они не закрывают отдельный production deployment gate. Знаменатель и общий статус приведены в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
