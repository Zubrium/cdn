# Observability — статус приёмки

Текущий disposable run r221 подтвердил **8/10** сценариев Observability. `OBS-006` и `OBS-008` заблокированы отсутствующими live Collector/OpenObserve inputs: `OBS_TEST_OTEL_ENDPOINT`, `OBS_TEST_OTEL_FAILURE_ENDPOINT`, `OBS_TEST_OQ_SEARCH_URL`, `OBS_TEST_OQ_AUTH`. Current report: [r221 integration](../output/test-report-integration-mvp-20261204-r221-full.json).

Ранее r202 проходил live OTLP/OpenObserve, однако этот результат не засчитывается для текущего release status без повторного запуска на проверяемом checkout. Поднимите отдельный digest-pinned disposable stack с loopback-портами, run-scoped credentials и tmpfs; выполните `python3 tests/qa/run-test-suite.py ci --integration --only obs-integration` с этими переменными. До cleanup зафиксируйте container/network/port/temp inventory; удалите только ресурсы текущего run и проверьте, что endpoints и private files исчезли.

Admin notifications — отдельный browser scope UI-POL-013, не входящий в OBS-001..010. r216 подтвердил авторизованный SSE, `no-store`, reconnect и disabled profile без polling. Не проверены начальный empty state и refresh после доставленного event; задача находится в [общем TODO](TODO-admin-snapshots-content-files.md).
