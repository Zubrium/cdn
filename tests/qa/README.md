# Website Engine test runner

`run-test-suite.py` — единая точка запуска проверок с машинно-читаемым отчётом,
статусами продуктовых ledgers (включая `WEB-001..WEB-039` и
`ROUTER-PATH-001..002`), диагностикой падений и CI-гейтами. Runner не имеет
fallback на живой API, PostgreSQL или S3: интеграционные проверки включаются
только явным `--integration` и только с подтверждёнными disposable-переменными.

## Команды

```sh
python3 tests/qa/run-test-suite.py run
python3 tests/qa/run-test-suite.py ci --with-build
python3 tests/qa/run-test-suite.py status
python3 tests/qa/run-test-suite.py diagnose
python3 tests/qa/run-test-suite.py diagnose --gate website-unit
tests/qa/run-release-checks.sh
tests/qa/run-release-checks.sh --integration-env /path/to/private-disposable.env
tests/qa/run-release-checks.sh --integration-env /path/to/private-disposable.env --with-e2e
```

- `run` и `ci` выполняют гейты из `tests/qa/gates.json` плюс `go test`, `go vet`,
  `go build` для каждого модуля `go.work`. `--with-build` проверяет
  синтаксис runtime публичных фич.
- `--integration` включает disposable-проверки `website-integration` и
  `router-cas-integration` и `obs-integration`; каждый гейт требует свои переменные из `requires_env`.
  `website-integration` принимает `WEBSITE_TEST_S3_MOCK=1` вместо endpoint/keys,
  но по-прежнему требует run-specific PostgreSQL DSN, bucket и
  `WEBSITE_TEST_DISPOSABLE=1`. Он также требует run-scoped Docker wrapper
  (`WEBSITE_TEST_DOCKER_BINARY`) из `tests/qa/docker/up.sh`: wrapper закрепляет
  disposable context и sanitized config для операций над QA-стеком. Media и
  Prerender используют отдельный Docker CLI с явными `--host` и mTLS-файлами;
  переменные `WEBSITE_QA_SANDBOX_DOCKER_HOST`, `..._CA_FILE`,
  `..._CLIENT_CERT_FILE`, `..._CLIENT_KEY_FILE` передаются `up.sh` только для
  текущего disposable run. Executor должен быть отдельной VM/Engine, не default
  context и не рабочим Vitasil daemon. Его client certificate root-equivalent
  для этого Engine. `up.sh` проверяет, что исходные TLS-файлы находятся под
  run-specific `TMPDIR`, копирует их в закрытый `DOCKER_CONFIG/sandbox-tls`, а
  `down.sh` удаляет только эти три файла вместе с ресурсами данного run.
  При создании нового стека задайте `WEBSITE_TEST_MEDIA_IMAGE` с локальным
  образом и точным sha256 digest; `up.sh` проверяет pin и записывает образ в
  приватный run env.
  Для WEB-020 задайте `WEBSITE_QA_PRERENDER_IMAGE`
  с локальным образом Prerender и его digest. `run-website-router-e2e.sh`
  также требует `WEBSITE_QA_MEDIA_IMAGE` с локальным digest-pinned media image;
  этот сценарий проверяет подготовку приватного Content media перед locale fan-out.
- Disposable стек поднимается через `tests/qa/docker/up.sh` только с явным
  `DOCKER_CONTEXT` проверенной изолированной среды и удаляется через
  `tests/qa/docker/down.sh` для того же context и `WEBSITE_TEST_RUN_ID`.
  Browser QA использует отдельный checkout и `tests/qa/browser/prepare-checkout.sh`;
  перед write-сценариями обязателен `tests/qa/browser/verify-target.sh`.
- `--only PREFIX` / `--skip PREFIX` фильтруют гейты по префиксу ID.
- `--strict-scenarios` требует `pass` для всех сценариев всех ledger, включая integration.
- `run-release-checks.sh` выполняет полный sweep репозитория: boundary lint, Go
  test/vet/build по всем профилям, binary smoke build, frontend
  lint/test/build, ledger-валидаторы, unified gates и, по явным флагам,
  disposable integration и headless Compose acceptance. `--with-e2e` требует
  свежий GitHub-hosted runner; browser QA выполняется отдельным workflow.
- `tests/qa/run-website-router-e2e.sh` — исторический E2E-runner для удалённого Admin.
  Текущая headless-приёмка: `tests/qa/run-headless-configuration.py`.
  До удаления Admin он создавал отдельную копию чекаута, собирал в ней Admin и `bin/zubrium`,
  поднимает run-specific PostgreSQL/MinIO, проверяет target через
  `browser/verify-target.sh`, выполняет Playwright-сценарии через Go-ledger shim
  (`tests/e2e`) и требует точные строки `PASS E2E-PUB-001`, `PASS E2E-LOC-001` и
  `PASS E2E-RET-001`; locale-preference выполняется до retirement, пока route
  targets ещё активны.
  `WEBSITE_E2E_CACHE_PROXY_PORT` дополнительно включает `CACHE-009` через
  установленный nginx. Runner использует отдельный loopback-порт, проверяет
  gzip и cookie-варианты и хранит кэш в каталоге текущего прогона.
  Runner требует четыре `WEBSITE_QA_SANDBOX_DOCKER_*` переменные и формирует
  одну общую секцию `sandbox_executor` для Media и Prerender; per-worker
  `docker_binary` больше не является контрактом.
  Логи и артефакты прогона остаются в `output/e2e/<run-id>/`; Docker-стек,
  приватный env-файл и временная копия удаляются только для этого run ID.
  Docker CLI, Compose и Atlas используют этот же явный context; `default`
  автоматически не выбирается.
  MinIO не реализует S3 public access block, поэтому runner поднимает
  `tests/e2e/s3-boundary-proxy.py`: он отвечает только на проверку приватности
  bucket и прозрачно проксирует остальные S3-запросы в MinIO, сохраняя
  подписанные Host/path/query/body. Каждое перехваченное обращение пишется в
  `output/e2e/<run-id>/s3-proxy.log`. Версия Atlas проверяется через
  run-specific wrapper, который использует закреплённый `arigaio/atlas:1.3.0`.
- `tests/qa/run-router-path-red.sh` исполняет unit-сценарии `ROUTER-PATH-001..002`
  с Go race detector: одинаковая path-доставка через разные Host/Forwarded headers
  и конкурентная запись одного глобального path. Disposable ресурсы не требуются.
- `tests/qa/run-router-cas-red.sh unit` проверяет replay committed locale CAS после
  потерянного acknowledgement с race detector. `integration` запускает отдельный
  `ROUTER-CAS-001` на run-specific disposable PostgreSQL/S3 и требует обычные
  `WEBSITE_TEST_*` переменные, но не требует Prerender image; выбирайте только
  изолированный Docker context. Сценарий проверяет конкурентное обновление target,
  reconstruction repository и recovery по durable idempotency receipt.
- `status` печатает краткую сводку последнего отчёта, `diagnose` — причины
  провалов и заблокированные сценарии.

По умолчанию отчёт пишется в `output/test-report.json`, логи — в
`output/test-logs/`. Оба каталога ignorable.

## Статусы сценариев

Runner комбинирует три источника:

1. `tests/qa/*-scenarios.json` — объявленное покрытие и статусы module ledgers,
   включая `router-path-scenarios.json`.
2. Логи продуктовых гейтов: `--- PASS/FAIL/SKIP: TestX/WEB-NNN` из `go test -v` переопределяют ledger-статус, поэтому отчёт отражает
   реальный прогон.
3. Если для сценария нет свежей строки `PASS/FAIL/SKIP`, runner не принимает
   сохранённый из прошлого прогона `pass`: сценарий получает `not_run`. Явный
   ledger `blocked` остаётся `blocked`. Для integration-сценариев свежий вывод
   появляется только при `--integration` и настроенных disposable ресурсах;
   для E2E требуется отдельный browser harness.

Большинство mappings используют `TestName` или точный путь Go subtest и требуют
совпадающий `acceptance-scenario` marker. Для сценария, исполняемого отдельным
shell/browser runner, допустим `Script/<SCENARIO-ID>`. Валидатор требует, чтобы
путь был repository-relative `.sh` файлом, содержал точный комментарий
`# acceptance-scenario: <SCENARIO-ID>` и печатал строку
`<SCENARIO-ID> PASS:`. Это фиксирует владельца исполняемого сценария, не выдавая
его за Go-тест; результат берётся из evidence соответствующего runner.

`tests/qa/run-website-red.sh integration` исполняет каждый integration-символ в
том Go-модуле, где лежит centralized test file, и требует реальную строку
`--- PASS: TestX/WEB-NNN`. Сценарии публикации и retirement подключают
дополнительный тег `website_orchestration_acceptance`. После сбоя runner
продолжает проверять остальные сценарии и возвращает ненулевой exit code.

Сценарий со статусом `blocked` исключается из знаменателя coverage-gate, но
остаётся видимым в отчёте и `diagnose`. Сценарий с `coverage_status: gap` никогда
не становится `pass` без реального исполняемого subtest.

## Локальные проверки генератора отчёта

```sh
python3 -m unittest tests/qa/test_run_test_suite.py tests/qa/test_scenario_ledger.py
```

Проверки реализации Core, включая Coordinator, storage и нагрузочные тесты, выполняются в репозитории Core. CDN проверяет свои адаптеры и продуктовые сценарии с закреплённой версией Core.
