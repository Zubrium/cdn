# Observability — статус приёмки

Текущий disposable run r227 подтвердил **10/10** сценариев Observability и 1/1 integration gate. Evidence: [r227 report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [test log](../output/e2e/mvp-20261204-r227-obs/obs-integration.log), [cleanup verification](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). Отдельно r226 integration run был blocked на отсутствие live endpoints; его результат заменён точным current-run evidence r227 и не отражает итоговый статус OBS.

Admin notifications входят в отдельный browser scope UI-POL-013, а не в OBS-001..010. r229+r230 проверили **5/5** subchecks: авторизованный SSE/no-store, reconnect, disabled profile без polling, начальное empty state и обновление списка доставленным event. Playwright: [r230](../output/e2e/mvp-20261204-r230-ui013/playwright.log); точный cleanup проверен.

Deployment limitation не меняет результат OBS-001..010: отдельный app container в disposable Compose run r227 отказался стартовать на prerender sandbox preflight. Live Observability tests прошли на disposable host-process profile; это не является доказательством штатного full-profile Compose запуска. Этот блокер отслеживается в [общем TODO](TODO-admin-snapshots-content-files.md) и [QA report](QA_REPORT.md).
