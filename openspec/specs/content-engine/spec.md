## Purpose

Определяет действующие требования и границы контракта «Content Engine: целевая спецификация».

## Детальные требования

### Content Engine: целевая спецификация

Статус: согласованная граница Content для новой архитектуры. HTTP-контракт и реализация могут уточняться только вместе с этой спецификацией и приёмочными сценариями.

#### Зафиксированные продуктовые решения

- Records, translations, drafts, publication pointers и history принадлежат системе и конкретной locale. Для их просмотра и редактирования не требуется выбирать страницу или snapshot. `/site` владеет моделью и структурой, `/content` — значениями records и публикацией.
- Редакционный выбор принадлежит `(page_id, locale, placement_id, input_key)`. Snapshot ID нужен для проверки актуальной структуры и сборки runtime, но не является ключом хранения выбора. Snapshot fork не вызывает Content и не копирует/сбрасывает selections.
- Выборы для отсутствующих в текущей структуре placements сохраняются как orphaned: редактор предупреждает об этом, runtime их пропускает, а возврат того же стабильного ID активирует выбор снова.
- `x-media` разрешён отдельно в feature `arguments` и `dataInputs`. Admin обязан указывать `schema_kind=arguments|dataInputs`; сервер берёт профиль только из соответствующей области pinned manifest, поэтому одинаковый путь в двух областях не неоднозначен.
- Редактор global Content не требует выбрать страницу для обычного record editing. Перед выбором Core file он получает список активных страниц и trusted placements их последних ready snapshots, группирует все `dataInputs` media profiles по model field и ждёт готовности каждого применимого derivative до изменения draft. Если страницу или свежую projection нельзя проверить, подтверждение media selection блокируется, но обычное редактирование полей остаётся доступным. Для поля без активных media consumers preparation contexts отсутствуют.
- Одна команда публикации фиксирует в одной locale-операции текущие records и selections всех страниц. Locale revision защищает весь набор от конкурентных изменений; история хранит этот набор как единый publication. Изменения другой locale независимы.
- После commit запускается durable fan-out на затронутые активные `(route, locale)` targets через единственный Router и единственный публичный listener. Это не ветка/branch-модель. Ошибка сборки или CAS одного route не откатывает Content и не меняет прежний target этого route; результат хранится отдельно по target и допускает повтор.
- При переходе с прежнего snapshot-scoped механизма старые selection records и их индексные записи удаляются на чистой инициализации; значения не переносятся и не участвуют в новой механике. Глобальные locale workspaces, records, drafts, publication history и delivery intents остаются данными Content и не удаляются вместе со selections.
- Restore истории создаёт новый draft и никогда не публикует его автоматически. Новая singleton-сущность получает одну пустую draft-запись, но остаётся неопубликованной до явной публикации.
- Digest `ContentModelProjection` вычисляется по каноническому JSON `dataModel`: порядок ключей JSON-объектов не меняет digest. Это сохраняет проверяемость projection после durable workflow round-trip через PostgreSQL `jsonb`; значения, типы и порядок элементов массивов остаются значимыми.

Подробные инварианты API, CAS, хранения, runtime и восстановления приведены ниже и в [контракте Site Editor](../site-editor-workspace/spec.md), [контракте snapshot trees](../snapshot-trees/spec.md) и [feature runtime](../feature-runtime/spec.md).

#### Владение данными и границы

Website owns the system-wide `dataModel` and each page's immutable structure separately. System model changes are shared across all pages and do not create or modify a page snapshot. Page snapshot owns one page's placements and structural bindings; it contains no route. Content does not create or edit either Website-owned contract.

Website owns the system-wide data model schema. Content receives that schema through a trusted, read-only projection and owns records, drafts, published records, locale publication pointer, and publication history. Every record belongs to one configured locale and has its own server-generated record ID; translated records are separate records linked by a stable `translation_id`. Draft, publication pointer, history, and revision are independent per locale. Pages share the same locale-specific records. Placement selections/order are separately scoped to `(page_id, locale)` and reference records in that locale. Content can be opened, edited, saved, restored, and published without selecting a page or snapshot.

Content Engine does not call Website Engine and receives no Website facade/resolver. Trusted outer Presentation/composition obtains immutable projections through the registered capability path: a system-scoped `ContentModelProjection` (model revision/digest and validated `dataModel`) for global content operations, and an optional page-scoped `PagePlacementProjection` (page ID, selected page snapshot ID/revision/digest and placements/bindings) only when reading or mutating that page's selections. These typed DTOs are never decoded from client-controlled request bodies. Content validates their digests and scope on each operation. Runtime projections combine the locale publication with selections by stable page ID; snapshot identity is build input, not editorial storage identity. Core is the only persistence gateway for `data.records`; byte access remains through Core.

In `data.records`, locale workspaces/current publication/history are stored in the canonical global scope. Page selections use the stable Website `page_id` as their scope and have their own revision/CAS. Namespace selectors identify `page_id`, locale, and record type. Namespaces and payload budgets remain configured through Core. Snapshot creation never initializes, copies, or blocks on Content data.

В v1 одна рабочая область является одним bounded JSON aggregate: объём draft и опубликованного содержимого не превышает активный `Core MaxPayloadBytes` Core (верхняя граница Core — 16 MiB). Сохранение сверх лимита отклоняется полностью с `413`; часть записей не применяется. Список истории публикуется курсорно, а записи одного workspace загружаются одним запросом, чтобы сохранять draft и selections атомарно. Если фактический контент регулярно достигает лимита, следующая версия должна перейти на staging revisions/chunks с атомарной сменой указателя, не увеличивая скрыто лимит Core.

Все люди и сервисные интеграции аутентифицируются как один тип пользователя. Чтение Content требует уровень `1` в настроенной группе `content`; изменение черновика, порядка записей, выборов размещений и удаление записи требуют уровень `2`. Публикация, восстановление и просмотр истории используют те же индивидуальные групповые права: read требует `1`, запись — `2`. Сервер повторно проверяет права на каждый запрос.

#### Locale configuration and translated records

Content owns the system locale catalog: the configured supported locale codes, one required `default_locale`, and a revision used for CAS. Operators manage this catalog through the Admin Content API. Locale codes are canonical BCP 47 language tags; duplicates after canonicalization are rejected, and the default must be in the supported list. Removing a locale is rejected while it has draft or published records, page selections, publication history, a pending delivery intent, or an active Router target; operators must explicitly resolve those references first.

Each record has one `locale` and one stable `translation_id`; its server-generated `id` remains unique to that locale's record. A translation group contains at most one record per locale and is constrained to one entity. Creating a translated record uses the existing translation ID; creating a new group generates it server-side. Record validation, uniqueness, singleton cardinality, draft revision, publication pointer, and history are evaluated independently per locale. Locale is required on workspace reads/writes, publication, history, and restore. A publish affects only that locale.

A placement selection is also locale-scoped. Collection order and selected record IDs reference records of the same locale; the page snapshot may therefore have different selections/order per locale. At render time, only the selected locale's published records and selections are projected. A missing translation is omitted or yields the documented empty input for that port; values from another locale are never substituted.

#### Рабочая область контента

Admin selects a locale to work with global records. The page/placement selector is optional and is used only for selection editing. External Content Presentation supplies the trusted system `ContentModelProjection` for record operations and, only for page-selection operations, the `PagePlacementProjection` for the current ready snapshot of the selected page. Workspace returns locale records and publication state regardless of page selection. A page selection response adds that page's selections/order and current placement projection. Neither projection is client-authored, and Content does not persist Website structure as authoritative state.

`PUT /workspace` saves the complete record draft for exactly one locale with `expected_revision` CAS and increments that locale's revision. Page selection drafts use a separate page-scoped operation and `expected_selection_revision`; editing them does not require or change the global record draft. New records carry a request-local `client_key`; translated records may include the existing server-generated `translation_id`, while new groups omit it and receive an ID from Content. The response maps client keys to generated record IDs and translation IDs. Reusing a translation ID requires the same entity and an unused locale. Uniqueness and singleton constraints are enforced within the locale. Repeating `Idempotency-Key` with the same payload before the next successful mutation returns the prior response; a changed payload conflicts. Receipts are stored atomically with their owning state, and stale revisions are rejected by CAS. Deleting a locale-specific record atomically removes references to it from all draft and published page selections in that locale, without affecting translations or other locales.

Черновые значения необязательны, включая вложенные поля; обязательность проверяется для публичных отправок Forms, а не для редакционного контента. Content проверяет тип каждого переданного значения, enum/options, адреса файлов и ссылки на существующие поля. Значения неизвестных или удалённых полей сохраняются в черновике, помечаются редактором как orphaned и не могут быть опубликованы, пока их не очистят либо не восстановят схему. Это позволяет безопасно адаптировать данные при изменении Website `dataModel`.

A `many` entity allows zero or more system-wide records in each locale. For `singleton`, Content creates exactly one empty draft record per configured locale when that locale's workspace is first initialized for the current system model revision; initialization is idempotent. Clearing a singleton preserves its locale-specific record ID. A singleton is not published until explicit publication for that locale.

Выборы размещений задаются `page_id + locale + placement_id + input_key` и содержат режим `all` либо упорядоченный список `record_ids`. Каждое размещение должно относиться к тому же `page_id`, который подтвердил trusted Website projection. Content проверяет placement/input и связанную сущность по текущей структуре выбранного ready snapshot; все выбранные IDs должны принадлежать этой сущности и locale. Порядок и выборы хранятся независимо для каждой locale и `page_id`, поэтому новый snapshot той же страницы сохраняет привязки при неизменных placement IDs. Если текущая структура больше не содержит placement/input, выбор остаётся в draft и publication, отображается как orphaned с предупреждением и не попадает в runtime projection; восстановление ID снова активирует его. Удаление записи атомарно удаляет ссылки на неё во всех page selections выбранной locale. Runtime читает только опубликованные записи и selections выбранной locale.

#### Публикация и история

`PUT workspace` saves the records draft for one locale and increments the locale workspace revision. Page-selection saves use both the locale workspace revision and an independent per-page selection revision; every page-selection mutation also increments the locale workspace revision. `POST /workspace/publish` atomically reads and fixes the locale's records plus every page's current draft selections as one immutable publication, advances that locale's published revision and appends locale-scoped history. The expected locale workspace revision protects the complete read set, so concurrent changes to any page selection cannot be omitted. Incomplete editorial fields are allowed; invalid links, incompatible values, orphaned entity/field and invalid active selections reject publication without partial changes. Orphaned selections remain preserved but inactive.

История содержит опубликованные snapshots locale records и всех page selections, пригодные для точного воспроизведения. Восстановление истории создаёт новые draft records и selections по `page_id` с текущими expected revisions; оно не меняет текущую публичную публикацию. Для публикации восстановленного состояния требуется обычная отдельная команда `publish`. Удаление истории и автоматическое истечение срока хранения не поддерживаются.

Каждая мутация использует revision/idempotency, согласованные с общими ограничениями Core `data`. Сохранение, удаление, reorder, публикация и восстановление либо фиксируются полностью, либо не изменяют рабочую область. Устаревшая revision возвращает conflict и свежие revision; автоматическое слияние конфликтующих черновиков запрещено.

#### Автоматическая публикация страниц

Content publication commits one locale's records and all page selections and then starts one durable Coordinator fan-out for that locale. Composition resolves the active Router route targets and their current page snapshots; for each affected `(page_id, page_snapshot, route, locale)` target it combines the trusted Website projection, committed locale publication, and selections keyed by `page_id` into immutable build input. Website builds the corresponding artifact; orchestration independently CAS-switches each associated Router route/locale target. Content publishing does not create or mutate a structural snapshot.

Content publication itself succeeds when its atomic Content commit succeeds; route activation is an asynchronous durable workflow with per-route/per-locale results. A build or CAS failure does not roll back Content publication or remove prior artifacts. Successful independent route targets may switch while failed targets remain unchanged; the workflow reports each outcome and supports safe retry. Duplicate work is idempotent by publication revision, page, route, and locale. A stale build is rejected when a newer publication for that locale supersedes it. Draft-only saves do not start rebuilds.

The same atomic Content commit must persist a Content-owned, versioned delivery
intent for the fan-out. It pins the locale, committed Content publication
revision, trusted system-model revision, and a server-derived stable identity;
it does not contain credentials, Router operations or client-selected targets.
The intent and publication history are distinct: delivery state can advance
without mutating immutable history. Commit failure leaves neither a new
publication nor its intent. A successful commit is returned as success even
if a later dispatch is unavailable.

The system has one Router listener and one route registry. Each locale
publication has a single delivery acknowledgement. The workflow still
tracks activation separately for each affected route and locale.

Trusted composition recovers pending intents after restart and submits the
registered workflow through the typed process-local bus. Recovery is bounded
and uses explicitly configured operational limits; duplicate submit, lost
acknowledgement, concurrent recovery and process termination cannot lose an
intent or create duplicate logical fan-out. Completion of delivery means the
durable workflow start is confirmed, not that route activation succeeded.
Outcomes of the latter remain in the publication workflow. A newer publication
must prevent a delayed older build from replacing its route target. Existing
uncompleted publications and receipts are preserved and reconciled before any
format migration; they must not be silently deleted or assumed delivered.
If the trusted target registry has no route for a locale, delivery does not
acknowledge its intent or create an empty workflow; the intent stays pending
until a later configured startup supplies a target. Dispatch failure before a
confirmed workflow start has the same retry behavior. Concurrent delivery may
submit the same stable idempotency identity more than once, but it must resolve
to one durable workflow and tolerate repeated acknowledgement.

#### Создание дочернего page snapshot

Website snapshot fork меняет только структурное дерево Website. Content не участвует в workflow, не копирует selections, не инициализирует записи и не удерживает child в `provisioning`. Selection identity — это `page_id + placement_id + input_key`; после fork существующие selections страницы автоматически применимы к child, когда стабильные IDs совпадают. Новые placements появятся в Content page-selection projection после публикации структуры и будут иметь пустое состояние, пока редактор их не настроит. Placement, исчезнувший из активной структуры, остаётся orphaned до восстановления ID или явного удаления оператором.

Схема/placements входа версионированы, связаны с Website revision/digest и используются Content только для проверки активного редактирования selections и построения runtime. Coordinator хранит только opaque payloads и результаты; движки не вызывают друг друга напрямую.


#### Публичная выдача, формы и файлы

Content не принимает публичные отправки и вложения форм: это область Forms и Loader. Content не публикует произвольные HTTP endpoint или внешние origins. Схема публичной формы и её обязательные поля проверяются Forms; редакционные записи Content остаются частично заполненными.

Ссылки на медиа в значениях содержат Core file ID. При авторизованном изменении Content проверяет существование и доступность файла через Core capability; Content никогда не возвращает байты и не делает файл публичным. Публичную выдачу создаёт только явно настроенный Router route; фактическое чтение файла повторно авторизуется через Core. Идентификатор в опубликованном содержимом сам по себе не раскрывает приватный файл. Производные медиа, если они потребуются, являются отдельными Core-файлами и генерируются отдельным workflow; оригинал не заменяется автоматически.

#### Приёмочные сценарии

- Website `dataModel` и structural bindings отображаются read-only в Content, а mutation Content API не меняет Website config.
- Locale catalog CAS, canonical BCP 47 validation, default membership, locale removal guards, global workspace/revision/publication/history per locale, one record per locale in a translation group, and same-locale selection validation.
- Open, read, save, restore, and publish Content with no page or snapshot selected.
- Stable `page_id` selections survive snapshot changes; an absent placement remains visible as orphaned and becomes active again when its ID returns.
- Publishing one locale captures records and selections for every page exactly once and starts one locale fan-out; independent route/locale CAS results include partial failures and preserve each failed prior target.
- Crash after Content commit but before fan-out submission, lost start acknowledgement, restart and concurrent recovery preserve the intent and produce one logical workflow; Content response follows the commit result. Test failed Content commit, dispatcher outage, duplicate recovery, newer-publication stale protection, and existing in-flight data on disposable PostgreSQL.
- Создание, изменение, сортировка и удаление записей проверяют типы, orphaned данные, CAS-конфликты, idempotency и group levels `0/1/2`.
- Пустая singleton-сущность получает одну пустую запись, повторная инициализация не создаёт вторую, очистка сохраняет ID.
- Выборы `all` и `ids` проверяют наличие placement/input в рамках `page_id`, связанную сущность, порядок ID и удаление записи с очисткой ссылок во всех страницах locale.
- Публикация атомарно фиксирует записи и выборы; история воспроизводит публикацию; restore создаёт новый черновик и не меняет публичную ревизию.
- Website snapshot fork neither calls Content nor waits for Content data; stable page/placement IDs preserve existing selections.
- Content accepts only system-scoped records and page/locale selections in the current format. Startup does not migrate or delete legacy records.
- Проверить пределы JSON и engine-data, malformed/duplicate IDs, параллельные записи, отмену context и безопасное отсутствие Core/Website storage обхода.

## Requirements

### Requirement: Content Engine: целевая спецификация

Система MUST обеспечивать следующее поведение: Публикация атомарно фиксирует записи и selections и инициирует доставку затронутым маршрутам. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Одна locale публикуется для нескольких страниц
- **THEN** Публикация атомарно фиксирует записи и selections и инициирует доставку затронутым маршрутам
