# Zubrium Website Engine

Модульная платформа для управления сайтами и их публичной выдачи. Единственная product composition root и исполняемое приложение находятся в `main/`; Core, engines, workers и Presentation остаются независимо собираемыми Go-модулями.

## Структура

- `core/` — закреплённый Git submodule [Zubrium Core](https://github.com/Zubrium/core), который содержит идентичности, доступ, файлы, scoped engine data и durable Coordinator.
- `engines/` — Website, Loader, Content, Forms и Router workflows.
- `workers/` — фоновые обработчики.
- `presentation/` — HTTP adapters и внешние API.
- `main/` — конфигурация, profile и композиция приложения.
- `frontend/admin/` — React 18 + TypeScript Admin SPA.
- `spec/` — архитектурные и модульные контракты; OpenAPI 3.1 находится в `spec/presentation/openapi/`.
- `tests/` — Go/frontend tests и acceptance matrix.

Внешние HTTP-маршруты имеют вид `/api/...` без версионного префикса. OpenAPI `info.version` остаётся метаданными документа и не задаёт URL.

## Разработка

При клонировании загрузите Core вместе с проектом

```bash
git clone --recurse-submodules <repository-url>
```

Для существующего checkout выполните `git submodule update --init`.
Website Engine использует опубликованную версию Core из `main/go.mod`.
Для обновления измените версию модуля и закреплённый commit в `core/`
на соответствующий тег репозитория Core.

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
