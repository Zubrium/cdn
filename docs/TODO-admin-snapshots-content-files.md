# Active release blockers

Состояние на 5 декабря 2026 года, branch `readiness-20261123`, проверенный checkout `451df724ec16df569d906150cd93fceb97e2b94d`.

**Активных обязательных release blockers нет.** Объявленный functional acceptance scope прошёл 186/186 независимых сценариев; full-profile Compose deployment gate `DEPLOY-COMPOSE-001` прошёл 1/1. Итого 187/187 обязательных acceptance пунктов PASS. Подробные результаты и ограничения приведены в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).

## Последняя проверка deployment gate

- Run: [Compose acceptance 47542283641](https://github.com/Zubrium/cdn/actions/runs/47542283641), GitHub-hosted Ubuntu 22.04; verified checkout `451df72`.
- Результат: конфигурация, full-profile startup, `/healthz=204`, readiness `204`, mTLS sandbox preflight, один публичный Router listener и `E2E-ROUTER-006` browser smoke — PASS.
- Staging: host `/var/lib/zubrium` → container `/var/lib/zubrium`; `prerender.staging_directory=/var/lib/zubrium/prerender`; UID:GID `1000:1000`, mode `0700`.
- Run-specific ресурсы удалены; cleanup проверил containers, network, volumes, images, Docker context, staging root, временный task root и занятые порты: остатка нет. [Preflight manifest](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt), [cleanup](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt).

Пользовательские `.claude/` и `.idea/LanguageServersSettings.xml` не входят в работу и остаются нетронутыми. Предыдущие неуспешные r253/r254/r258 evidence сохранены как диагностика; они не считаются PASS и не заменяют r259.
