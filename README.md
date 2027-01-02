# Zubrium Website Engine

Модульная платформа для управления сайтами и их публичной выдачи. Единственная product composition root и исполняемое приложение находятся в `main/`; Core, engines, workers и Presentation остаются независимо собираемыми Go-модулями.

## Структура

- [`Core`](https://github.com/Zubrium/core) — идентичности, доступ, файлы, scoped engine data и durable Coordinator.
- `engines/` — Website, Loader, Content, Forms и Router workflows.
- `workers/` — фоновые обработчики.
- `presentation/` — публичный Router и общий HTTP transport.
- `main/` — конфигурация, profile и композиция приложения.
- `frontend/` — проверка встроенного runtime публичных фич.
- `openspec/` — архитектурные и модульные контракты; OpenAPI 3.1 находится в `openspec/openapi/`.
- `tests/` — Go/frontend tests и acceptance matrix.

Управление ресурсами выполняется через Crico и защищённый mTLS Configuration RPC. Публичный Router обслуживает только настроенные пути. Его OpenAPI находится в `openspec/openapi/router.yaml`.

## Разработка

Go загружает Core при сборке из опубликованного модуля. Для обновления измените версию в `main/go.mod` и обновите `main/go.sum`.
Спецификации, тесты, Atlas migrations и SQL-схемы находятся в
[репозитории Core](https://github.com/Zubrium/core). Приёмочные сценарии
Website Engine проверяют тесты закреплённой версии Core через Go modules.
В QA ledgers префикс `core-module/` обозначает путь внутри этой версии.

Из корня создайте overlay централизованных тестов:

```bash
python3 tests/go-overlay.py > /tmp/website-engine-overlay.json
```

Затем выполните для каждого Go-модуля workspace из его каталога:

```bash
go test -overlay=/tmp/website-engine-overlay.json ./...
go vet -overlay=/tmp/website-engine-overlay.json ./...
go build ./...
```

Из `frontend/`:

```bash
pnpm test
pnpm lint
pnpm build
```

Интеграционные проверки требуют отдельных disposable PostgreSQL/S3 ресурсов. Не направляйте их на рабочие данные. Публичный Router listener должен быть размещён за внешним proxy; конфигурация и admission policy proxy принадлежат deployer.

Схема компонентов и зависимостей: [архитектура](docs/ARCHITECTURE.md). Активный статус и критерии реализации: [OpenSpec](openspec/changes/headless-hcl-configuration). Контракты проверки: [acceptance matrix](tests/ACCEPTANCE-MATRIX.md). Результаты QA и ограничения: [QA report](docs/QA_REPORT.md).
