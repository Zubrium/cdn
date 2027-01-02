# Управление CDN через HCL

Crico обращается к выделенному Configuration RPC Core. CDN регистрирует схемы ресурсов и выполняет операции через application API движков. Публичный Router обслуживает только сайт и явно настроенные публичные операции. Не проксируйте Configuration RPC через публичный Router.

## Подключение

Настройте `configuration_rpc` в конфигурации CDN. Пример значений для отдельного защищённого listener приведён ниже. Пути и адрес заменяются при развёртывании.

```yaml
configuration_rpc:
  system_id: site
  address: 127.0.0.1:9443
  certificate_file: /run/secrets/config-server.pem
  private_key_file: /run/secrets/config-server.key
  client_ca_file: /run/secrets/config-client-ca.pem
  signing_key_env: ZUBRIUM_CONFIG_SIGNING_KEY
  service_credential_env: ZUBRIUM_CONFIG_SERVICE_CREDENTIAL
  plan_ttl: 10m
  receipt_ttl: 24h
  operation_poll_interval: 1s
  operation_wait_timeout: 4m
  lookup_page_size: 100
  lookup_max_pages: 100
  max_resources: 1000
  max_request_bytes: 1048576
  max_header_bytes: 8192
  read_header_timeout: 5s
  read_timeout: 30s
  write_timeout: 5m
  idle_timeout: 1m
```

Секрет подписи задаётся в base64 и содержит не менее 32 байт после декодирования. Service credential принадлежит отдельной доверенной учётной записи Core с правами на необходимые операции движков. Оператор подключается со своим credential и клиентским сертификатом, его текущие права проверяются Core для каждого типа ресурса. Клиентский сертификат должен быть выдан указанным CA. Не храните ключи и credentials в HCL или Git. Ограничьте доступ к listener сетевыми правилами.

```sh
crico describe --url https://localhost:9443 --system site --ca ca.pem --cert client.pem --key client-key.pem --token-env CORE_TOKEN --env-file .env --timeout 30s
crico plan --url https://localhost:9443 --system site --ca ca.pem --cert client.pem --key client-key.pem --token-env CORE_TOKEN --env-file .env --timeout 30s --file docs/examples/headless/main.hcl --out plan.json
crico apply --url https://localhost:9443 --system site --ca ca.pem --cert client.pem --key client-key.pem --token-env CORE_TOKEN --env-file .env --timeout 5m --file docs/examples/headless/main.hcl --plan plan.json --yes
```

`describe` показывает доступные оператору типы и поля для активного профиля. План и журнал содержат состояние операции и должны храниться в защищённом месте. После потери ответа повторяйте применение того же плана с его журналом. При неопределённом результате без подтверждения движка операция остаётся заблокированной до сверки.

## Публикация сайта

`feature` импортирует проверенный ZIP из Core Files. `page` задаёт композицию и возможность наследования. `snapshot` фиксирует ревизию, дерево, метаданные и design tokens. `content_model`, `content_records` и `content_selections` задают данные и выборки. `content_publish` отдельно фиксирует ревизию Content.

Для выдачи создайте `build` с путём, locale, ревизией snapshot и опубликованной ревизией Content. `artifact_publish` проверяет и сохраняет артефакт. `site_route` активирует его через CAS. Зависимости задаются ссылками на outputs ресурсов или через `depends_on`. Неудачная сборка оставляет действующий маршрут без изменений.

`forms_schema` управляет схемами форм. `loader_settings` сохраняет настройки для следующего запуска. `shop_source` и `shop_policy` доступны в профиле с Shop. Операционные сессии, отправки форм и временные загрузки остаются вне конфигурации.

Пример `docs/examples/headless/main.hcl` описывает импорт четырёх фич,
вложенную композицию, публикацию Content, сборку, маршрут и Forms.
Замените тестовые идентификаторы и SHA-256 на значения загруженных ZIP.
Фича button используется как зависимость article. Для assets сайта
используется `match = "prefix"`. Маршруты Forms всегда точные и закрепляют
версию схемы. После применения повторите plan и проверьте отсутствие изменений.

Для проверки публикации на disposable Compose запустите
`python3 tests/qa/run-headless-configuration.py`. Отдельный workflow
`headless-product-load.yml` запускает smoke, peak или endurance профиль
публичных страниц и Forms. Peak и endurance измеряются отдельно от Core.
