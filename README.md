# Zubrium Website Engine

Модульная платформа для управления сайтами и их публичной выдачи. Единственная product composition root и исполняемое приложение находятся в `main/`; Core, engines, workers и Presentation остаются независимо собираемыми Go-модулями.

## Структура

- [Zubrium Core](https://github.com/Zubrium/core) — внешняя Go-библиотека для идентичности, доступа, файлов, scoped engine data и durable Coordinator. Версия закреплена в `main/go.mod`.
- `engines/` — Website, Loader, Content, Forms и Router workflows.
- `workers/` — фоновые обработчики.
- `presentation/` — HTTP adapters и внешние API.
- `main/` — конфигурация, profile и композиция приложения.
- `frontend/admin/` — React 18 + TypeScript Admin SPA.
- `spec/` — архитектурные и модульные контракты; OpenAPI 3.1 находится в `spec/presentation/openapi/`.
- `tests/` — Go/frontend tests и acceptance matrix.

Внешние HTTP-маршруты имеют вид `/api/...` без версионного префикса. OpenAPI `info.version` остаётся метаданными документа и не задаёт URL.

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
pnpm --filter @website-engine/admin typecheck
pnpm lint
pnpm --filter @website-engine/admin test
pnpm --filter @website-engine/admin build
```

Интеграционные проверки требуют отдельных disposable PostgreSQL/S3 ресурсов. Не направляйте их на рабочие данные. Публичный Router listener должен быть размещён за внешним proxy; конфигурация и admission policy proxy принадлежат deployer.

Схема компонентов и зависимостей: [архитектура](docs/ARCHITECTURE.md). Активный статус и критерии реализации: [TODO](docs/TODO-admin-snapshots-content-files.md). Контракты проверки: [acceptance matrix](tests/ACCEPTANCE-MATRIX.md). Результаты QA и ограничения: [QA report](docs/QA_REPORT.md).
