## Purpose

**Headless contract:** Browser editor controls and navigation below describe the
former Admin UI and are no longer CDN acceptance requirements. Content product
invariants are verified through authorized configuration resources and public
runtime scenarios. See `changes/headless-hcl-configuration` and
`changes/remove-admin-presentation`.

Определяет действующие требования и границы контракта «Приёмка редактора model-backed контента».

## Детальные требования

### Приёмка редактора model-backed контента

Целевой контракт плоской модели и записей определён в [SPEC-data-model.md](../data-model/spec.md). `/site` редактирует структуру модели и bindings; `/content` владеет record values, drafts, publication и редакционным выбором/порядком записей.

#### Зафиксированные решения для приёмки

- Одна система и одна locale-каталожная область. Records, drafts, history и publication pointers доступны сразу после выбора locale; страница/snapshot не требуются. Selections хранятся отдельно по `(page_id, locale, placement_id, input_key)`.
- Snapshot fork только меняет Website-структуру. Совпавшие stable IDs сохраняют выбор, отсутствующие selections остаются видимыми как orphaned и исключаются из runtime, а возвращение ID реактивирует их. Новый placement изначально не имеет выбора.
- Одна публикация фиксирует records и selections всех страниц для одной locale атомарно и создаёт одну запись истории и одно durable delivery intent. Router activation выполняется асинхронно отдельно для затронутых `(route, locale)`; частичный отказ не откатывает публикацию и оставляет прежний artifact неуспешной цели для безопасного retry. У системы один Router listener, branch scope отсутствует.
- Media `x-media` может объявляться в feature arguments и `dataInputs`. Запрос подготовки обязателен `schema_kind=arguments|dataInputs`; одинаковый path в разных областях не объединяется. Content хранит только исходный Core file ID и не публикует draft media reference до готовности требуемых derivatives.
- Record editing остаётся locale-global без page selector. До media selection Admin получает current trusted projection всех active pages, использует только последние ready snapshots и готовит файл для каждого `dataInputs` profile, связанного с model field. Ошибка чтения страницы, stale snapshot или отказ подготовки сохраняет прежний file ID и блокирует только подтверждение media picker; текстовые поля остаются редактируемыми. Поле без активных consumers не запускает derivative job.
- Selections со старым scope `page_snapshot` не читаются и не мигрируются. Инициализация не изменяет существующие записи.
- Restore истории создаёт draft без автоматической публикации. Новая singleton-сущность получает пустую draft-запись и также не публикуется до явного действия оператора.

#### Проверяемые сценарии

- Формы records строятся по model schema выбранного сайта. Проверяются field types, constraints, uniqueness, cardinality, media readiness и корректные typed bindings.
- Model entities поддерживают cardinality `many` и `singleton`. Новый singleton получает одну пустую draft-запись без автоматической публикации. Очистка сохраняет record ID; сервер отклоняет изменения cardinality, теряющие существующие records.
- Singleton `record`/`scalar` bindings разрешаются автоматически; `collection` остаётся массивом из нуля или одной записи. Для `many` проверяются ordered selections и стабильные record IDs.
- Records, drafts, history и публикация доступны по locale без выбора страницы/snapshot. Selections/order отдельно редактируются по стабильным `page_id + placement_id + input_key`; snapshot fork не вызывает Content, сохраняет совпавшие IDs, а отсутствующие selections показывает как orphaned и не выдаёт runtime.
- Одна публикация locale атомарно фиксирует records и selections всех страниц. Каждая page selection mutation также меняет locale workspace revision; публикация с устаревшей revision отклоняется. Partial route failure сохраняет прежнюю цель каждого неуспешного route и допускает повтор.
- Проверить отказ чтения старых `page_snapshot` selections без изменения записей. Global locale records, drafts, publication history и delivery intents сохраняются.
- Draft save использует optimistic revision. Publication выполняется отдельно, проверяет schema/media readiness и не публикует частичное состояние при validation error, stale revision или конфликте.
- History показывает публикации; restore создаёт draft и не публикует автоматически. Draft-only данные не попадают в public runtime.
- Удаление или изменение модели не теряет records скрыто. Очистка media references и удаление связанных memberships проверяются согласно Core/Forms contracts.
- API authorization проверяет direct group levels и отдельное право управления администраторами; проверки выполняются на каждом запросе. При отказе нет частичного изменения.
- Browser acceptance проверяет доступные controls, destructive confirmation, unsaved-change protection, keyboard behavior и viewport widths 360, 390, 768 и 1280 CSS px.
- Independent synthetic features проверяют catalog, detail с уникальным route lookup и ordered collection; отдельные disposable PostgreSQL/S3 сценарии проверяют persistence, recovery и media delivery.
- Реальные feature placements проверяются в изолированной disposable среде. Не использовать рабочие API, credentials, базы, buckets или файлы.

#### Статус

Эти критерии являются требованиями, а не заявлением о прохождении. Результаты, команды и ограничения проверок записываются в [QA_REPORT.md](../../../docs/QA_REPORT.md); незакрытые работы находятся в [TODO](../../../docs/TODO-admin-snapshots-content-files.md). Полная Website приёмка остаётся открытой до выполнения применимых сценариев и фиксации evidence.

## Requirements

### Requirement: Приёмка редактора model-backed контента

Система MUST обеспечивать следующее поведение: Публичная версия сохраняется до явной публикации. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Редактор меняет черновик записи
- **THEN** Публичная версия сохраняется до явной публикации
