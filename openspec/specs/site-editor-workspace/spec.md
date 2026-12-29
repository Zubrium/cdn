## Purpose

Определяет действующие требования и границы контракта «Site editor and model-driven content».

## Детальные требования

### Site editor and model-driven content

Workflow страниц и шаблонов задаёт этот документ. Контракт плоской модели определён в [SPEC-data-model.md](../data-model/spec.md); route targets — в [SPEC-router-engine.md](../router-engine/spec.md). Схемы CMS на уровне feature и связи между моделями/записями не входят в этот контракт.

Навигация Website workspace включает `Страницы`, `Версии`, `Дизайн-систему` и `Модель данных`; общий пункт `Настройки` в редакторе страниц отсутствует, а общие метаданные сайта доступны из Admin Settings. Backend bindings не входят в target-контракт. Выбор снапшота, предупреждения и общая кнопка сохранения остаются в шапке workspace во всех режимах. `/site/pages` является списком, а не встроенным мастер-детейлом: одна запись объединяет данные страницы и её основной/дополнительные маршруты, отдельными записями показаны файловые маршруты. Список поддерживает поиск по названию, URL, стабильному ключу и отображаемому имени фичи, группировку по первому сегменту URL и сортировку только для отображения.

Страница открывается на весь экран по `/site/pages/:pageId` с вкладками `Фичи`, `SEO`, `Поля страницы`. Размещение открывается по `/site/pages/:pageId/features/:placementId`, где настраиваются аргументы фичи, контентные `dataInputs`, параметры страницы/query и detail-ссылки. Оба маршрута сохраняют query выбранного снапшота. Переходы создают отдельные browser history entries, поэтому кнопка браузера «Назад» возвращает на предыдущий список или страницу; на экранах также есть явные ссылки возврата. На телефоне список и выбранная страница являются отдельными URL-экранами; это сохраняет рабочий draft, но не создаёт искусственную вложенную навигацию.

Файловый маршрут создаётся из списка и открывается по `/site/pages/files/:routeId`. Он выбирает готовый публичный файл из `/media` и задаёт фиксированный URL; режим отдачи файла настраивается отдельно в Router API через `target.disposition`. `/site` не хранит и не изменяет этот режим в snapshot. Параметры пути, regex и catch-all для файлового маршрута недоступны. Точный серверный и публичный контракт описан в [SPEC-router-engine.md](../router-engine/spec.md).

Упорядоченные редакционные списки поддерживают drag-and-drop за отдельную ручку с подписью. Порядок фич на странице, выбранных записей размещения, записей модели, элементов массивных аргументов и скалярных/объектных полей формы контента, включая табличный вариант, сохраняется в существующих данных редактора. Кнопки «выше/ниже» остаются доступной альтернативой для клавиатуры и точного перемещения. Перетаскивание не запускается со ссылок, полей и кнопок внутри строки.

#### Ownership

- `/site` owns the snapshot's structure: pages, routes, placements, SEO, design, the graphical data model, feature arguments, and typed `dataInputs` bindings from each placement to model entities and fields. All feature arguments are configured here.
- `/content` owns locale records, drafts, publication history, and page-scoped selection/order. It generates forms from Website's system-wide flat model and edits only each record's own `values`.
- `/media` owns uploads, file metadata, and deletion. Other editors may pick an existing authorized file; they never upload a file into a feature or record.
- Router owns mappings for its single configured public listener. `/site` selects the working Website snapshot; publishing a route target is a separate Router operation.

#### Target: dynamic pages and template library

Целевая Website API создаёт страницы динамически; сервер генерирует стабильный UUID каждой страницы и её root snapshot. `/site/pages` показывает страницы системы; создание синхронно завершает страницу в состоянии `ready` и возвращает её готовый root snapshot, создавая пустую страницу или копию точной текущей ревизии выбранного шаблона. Для страницы из шаблона пользователь задаёт имя, которое заменяет имя страницы в конфигурации шаблона. Создание не назначает URL: создание Router route и привязка artifact остаются отдельными workflow. У каждой страницы собственное дерево snapshots; общая системная модель данных и записи не копируются в snapshots страниц.

The system-scoped template library has a separate full-screen editor, not an implicit mode of the page editor. It edits the reusable page name, SEO, ordered feature placements, feature arguments, typed `dataBindings`, exact feature versions/dependency lock, typed page custom fields, and free insertion slots supported by the placement contract. Page custom fields support `text`, `textarea`, `number`, `boolean`, `select`, and absolute HTTP(S) `url` values; the custom-field schema and values are stored separately from SEO and runtime configuration. It does not edit route topology, public URLs, the system-wide data model, record values, or editorial selections. Slots allow adding any available feature into valid positions; they do not introduce shared HTML wrappers or lifecycle roots.

The page editor keeps SEO on the individual page and offers an independent custom-fields section. The Website editor's top navigation does not include a generic Settings item; site-wide metadata remains reachable from the Admin Settings area. Saving custom-field edits follows the normal snapshot workflow.

Creating a page from a template materializes its current configuration into an independent root snapshot. The template's custom-field schema and values are copied under that page ID in snapshot metadata, then can be edited independently. Later template edits or deletion do not change that page. Applying a template to an existing page is a separate explicit action: show a full structural replacement diff, then require confirmation. It creates a child snapshot in that page's tree, keeps the page ID and existing Router route bindings, and replaces page name, SEO, placements, arguments, bindings, and custom-field schema/values. System model, locale records, publication history, and selections remain independent. Selections with stable placement/input IDs remain available; selections whose IDs disappear become orphaned and are excluded from runtime until the IDs return. The applied template ID and revision are audit provenance only; runtime does not depend on the template.

Updating a template never changes existing pages. An explicit multi-page workflow may select several active pages whose latest snapshots are ready. Before any write, it shows the complete per-page before/after diff. One confirmation starts independent existing template-application operations, each with its own template revision, parent snapshot ID/revision, and idempotency key. A CAS conflict or other failure for one page is recorded as that page's result and does not stop attempts for later pages; no cross-page transaction or automatic refresh/retry is implied.

Template editing uses revision/digest compare-and-swap. Applying or creating from a template pins the exact current revision and revalidates feature versions, dependency closure, arguments, and bindings against the current system model. A stale template, missing build, incompatible binding, changed parent snapshot, or incompatible current model produces a controlled conflict without a partial page or snapshot. Content workspace revisions do not participate. Unsaved template/page drafts and replacement confirmation follow the existing workspace warning and destructive-confirmation patterns.

#### Model and placement editing

The flat data model is system-wide Website state with its own revision and digest; it is not part of a page snapshot. `/site/data-model` is a searchable list of models and `/site/data-model/:model` is a full-screen model page identified by the stable generated entity key. The page edits the model name, cardinality, and ordered fields, with enum/unique controls, drag ordering, labelled handles, and named up/down alternatives. There is no canvas, relation tab, connector, relation inspector, or empty relation state. Generated IDs are not presented as editable or primary labels. A model save does not create a child snapshot. Website validates all existing bindings before accepting a model change. Before removing or changing a bound field, the editor identifies affected bindings and requires an explicit decision.

Feature ZIP manifests use format 2. `arguments` defines values configured by `/site`; typed `dataInputs` defines only runtime input ports. Each placement binds a port directly to one model entity and stable field IDs and validates output type and route lookup against the pinned build. Relation paths and `relationIds` are rejected. The editor does not copy editorial values into arguments and does not choose records for a collection. The selected feature version and runtime ABI are part of the immutable placement contract.

Argument source controls match the route resolver: query values can populate a route-coercible scalar argument or an array of route-coercible scalars. A string argument declared with `format: "route"` can use `source: "route"` with a relative `path`; the editor resolves it to that string before the snapshot is saved, and a stale or unresolved route produces a warning that does not block the structural save. Domains and absolute route bindings belong to the external proxy. Objects and arrays of objects remain literal arguments and use nested controls. When a route capture, route argument, query binding, or media argument binding becomes invalid after a manifest or route change, the editor keeps the saved value visible as a repairable warning. Build-registry loading, an empty registry, and a missing pinned build are distinct states; a missing build explains how to restore or register the immutable build.

Page routes remain serialized to the existing `path`, `static`, `param`, `regex`, and `catchAll` nodes. The editor accepts a complete URL/segment as text and offers a visual segment builder for static text, named parameters, an optional catch-all, and regex presets for integer, number, slug, UUID, and date. Raw regex2 input remains available as an expert mode. The editor previews captured values and rejects duplicate capture names, empty matching patterns, `/` inside a regex segment, invalid catch-all placement, and malformed values before save; the server remains authoritative.

Each placement groups configuration under `Data sources`: page/path and query arguments, model content, and public values supplied to the feature. When an endpoint depends on a record, `/content` edits its model field and `/site` binds that field to a typed `dataInputs` port; `/site` does not register origins or configure request bindings. The feature manifest declares request and response contracts, and feature code performs the request and parses the response, as specified in [SPEC-feature-runtime.md](../feature-runtime/spec.md). Content bindings use readable model, field, and output names instead of generated IDs, describe the resulting projection, and state that actual records and their order are edited in `/content`. Stale direct bindings remain visible with an inline repairable warning after a route or model change.

The registry rejects format 1 and the retired manifest `content.*` CMS schema. There is no compatibility endpoint or data conversion for per-feature CMS records or `contentRelations`. Public form submission validation remains the explicit `form.submissionSchema` contract in the feature manifest.

#### Record editing and publication

`/content` selects a locale and presents shared `many` models as record collections and each `singleton` model as one record form. Records, drafts, history, restore, and publication are available without selecting a page or snapshot. A new singleton automatically receives one empty draft record and is not published until the user explicitly publishes it. Its form has no add, duplicate, reorder, or delete-record actions. Confirmed clear resets field values while retaining the record ID. Forms are generated from model field types; every CMS value may be omitted, while supplied values, uniqueness, and media references are validated. Record IDs are generated and remain stable across sorting and publication. Media fields select an existing file in `/media`.

Saving creates a revisioned draft scoped to one locale. Autosave and manual save retain local edits on network failures and revision conflicts. Page selection/order is edited separately by stable page ID and has its own selection revision; every selection save advances the locale workspace revision. Publishing is explicit and captures locale records and the current selections of all pages in one immutable publication; it does not create a structural snapshot. History restore creates a new locale draft and requires a separate publication. Only published records and selections are exposed to runtime, public HTML, and prerendering.

Collection bindings choose the entity and field projection in `/site`. In the page-selection view of `/content`, an operator chooses all published records or an ordered list of selected record IDs for each placement on one page. A catalog, detail page, and slider can therefore use the same `Product` records, with the slider showing a subset without duplicating product fields. Detail route lookup uses a bound unique model field.

#### Shared workspace behavior

The Website workspace uses one snapshot selection and one local structural draft for page structure, feature versions, arguments, placements, and bindings. Saving it creates a child snapshot. The system-wide data model has its own CAS save and does not create a child snapshot. Changing views or selecting another page preserves the structural draft; leaving the workspace, changing snapshots, or discarding a conflict requires an explicit decision. There is no persistent server-side structural draft. Content drafts and publication are independent of both Website saves.

The pages list supports search across page/file names, routes, feature keys and labels; grouping by the first route segment; and display sorting by manual route priority, name, route, or type. Display sorting never changes route priority. Page routes are edited from the full-screen page editor; the route dialog accepts a complete root URL or one child segment and offers the existing visual segment builder and expert regex syntax. File routes are edited separately and cannot include dynamic segments. Deep links between `/site/pages`, a page, a feature placement, and a file route preserve the selected snapshot and local structural draft. Existing role checks, revision checks, media-owner checks, unsaved-change warnings, and destructive confirmations remain enforced.

#### Acceptance criteria

Implementation and acceptance remain open. A synthetic independent-product scenario builds manifest-conformant feature ZIPs and exercises the flat model and page workspace without Vitasil dependencies.

- Create, rename and delete models and fields; preserve generated IDs for unchanged entities and reject operations that lose records.
- Exercise supported scalar, enum and media fields, singleton/many cardinality, validation errors and accessible list/page/form interactions.
- Configure arguments and direct scalar/record/collection `dataInputs`; reject missing models/fields and invalid bindings without partial structural saves.
- Save structural changes into a child snapshot while preserving the parent and Router route targets; keep record-value editing and publication in `/content`.
- Verify list/detail navigation, browser back/forward, responsive behavior, unsaved-change protection and keyboard access.
- Run applicable API/browser tests on disposable resources. Check current results and limitations in [QA_REPORT.md](../../../docs/QA_REPORT.md); keep incomplete work in [TODO](../../../docs/TODO-admin-snapshots-content-files.md).

## Requirements

### Requirement: Site editor and model-driven content

Система MUST обеспечивать следующее поведение: Навигация сохраняет выбор снапшота и защищает несохранённые изменения. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Редактор открывает страницу и выбирает снапшот
- **THEN** Навигация сохраняет выбор снапшота и защищает несохранённые изменения
