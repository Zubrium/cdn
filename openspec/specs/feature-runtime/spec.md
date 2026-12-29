## Purpose

Определяет действующие требования и границы контракта «Универсальный ABI статических фич».

## Детальные требования

### Универсальный ABI статических фич

#### Целевой ABI

Target ABI называется `static-lifecycle` и указывается в `manifest.json` как `runtime.abi`. `runtime.entry` указывает на локальный ESM entry; `runtime.styles` и `runtime.sharedStyles` задают CSS-ресурсы сборки. Runtime принимает только этот ABI.

Archive и Admin требуют явный массив `runtime.origins`. Для placement он пуст.
Массивы `runtime.styles`, `runtime.sharedStyles` и `runtime.sdk` можно опустить.
Если поле задано, оно должно быть массивом непустых строк без пробелов по краям.
Значение `null` недопустимо.

Entry экспортирует `render`, `hydrate`, `update` и `dispose`:

```ts
export type FeatureContext = Readonly<{
    placementId: string;
    featureKey: string;
    version: string;
    arguments: Readonly<Record<string, unknown>>;
    content: Readonly<Record<string, unknown>>;
    route: Readonly<{ path: string; params: Readonly<Record<string, string>>; search: string }>;
    systemAssets: Readonly<{ logoUrl?: string }>;
    collectionEndpoint?: string;
    detailLink?: Readonly<{ routeId: string; field: string; pathTemplate: string }>;
    sdk: FeatureSDK;
    media: MediaSDK;
    signal: AbortSignal;
}>;

export type MediaSDK = Readonly<{
    variant(primaryUrl: string, name: string): string | undefined;
}>;

export type ProviderCallContext = Readonly<{ signal: AbortSignal }>;
export type ProviderExports = Readonly<Record<string, (
    call: ProviderCallContext,
    ...args: readonly unknown[]
) => unknown | Promise<unknown>>>;

export type FeatureModule = {
    render(root: HTMLElement, context: FeatureContext, providers: Readonly<Record<string, ProviderExports>>): void | Promise<void>;
    hydrate(root: HTMLElement, context: FeatureContext, providers: Readonly<Record<string, ProviderExports>>): void | Promise<void>;
    update(root: HTMLElement, context: FeatureContext, providers: Readonly<Record<string, ProviderExports>>): void | Promise<void>;
    dispose(root: HTMLElement): void | Promise<void>;
};

export type FeatureProvider = {
    createProvider(context: Readonly<{
        dependencies: Readonly<Record<string, ProviderExports>>;
        publicFetch(url: string, options: Readonly<{
            method?: 'GET' | 'POST';
            headers?: Readonly<{ accept?: string; 'content-type'?: string }>;
            body?: string;
            signal: AbortSignal;
        }>): Promise<Response>;
    }>): ProviderExports | Promise<ProviderExports>;
};
```

`render` получает пустой lifecycle root и создаёт начальную разметку. `hydrate` получает уже сформированную Website/Prerender разметку и подключает интерактивное состояние, не заменяя root. `update` применяет новый context к тому же placement; `dispose` освобождает принадлежащие feature ресурсы. Завершение Promise `render`/`hydrate` означает готовность первоначального содержимого и необходимых для первого отображения разрешённых чтений; отказ изолируется в placement.

На одном root выполняется не более одной lifecycle-операции одновременно. При новом `update` runtime отменяет signal прежнего контекста, ждёт завершения текущей операции и применяет только самый новый ожидающий context. Замена placement отменяет текущий context, ожидает текущую операцию в пределах настроенного lifecycle timeout, вызывает `dispose` и только затем удаляет root. Ошибка или timeout одного placement не блокирует соседние. Feature прекращает работу по отменённому signal и не мутирует root после завершения операции.

Context содержит только публичные проекции выбранной страницы и system-wide published Content, плюс scoped SDK; в нём нет секретов, credentials, приватных Core file data, произвольных callbacks или выбора engine/module namespace. Страница не задаёт route: runtime получает текущие `path` и `params` от Router как request projection. Для prerender Composition закрепляет зарегистрированный `route_id`, его canonical path и route revision; path нельзя передать из feature arguments или Admin body. Каждый route prerender-ится отдельно, хотя path не входит в page snapshot или artifact manifest.

Поля `x-media` в arguments и `dataInputs` хранят в Admin/Content исходный Core file ID. Перед render Website заменяет его на публичный URL главного подготовленного варианта: для `raster-image` это первая rendition в порядке manifest, для `video` — `video`, для `image` и `file` — `original`. Один и тот же URL остаётся строковым значением поля. Для остальных объявленных вариантов placement получает только scoped `context.media.variant(primaryUrl, name)`, который синхронно возвращает URL того же media-поля либо `undefined`, если URL или имя не принадлежат placement. SDK не читает сеть, не возвращает Core IDs и не позволяет обращаться к вариантам соседних placements. Browser hydration и server prerender получают одинаковые значения и таблицу вариантов. Для нового unsaved placement подготовка адресуется точными `feature_key` и `feature_version` из ready-каталога; для сохранённого placement — snapshot и placement ID. Запрос всегда указывает `schema_kind` со значением arguments или dataInputs.

Единый аргумент-маршрут для контента, форм и внешних бэкендов объявляется в manifest как обычный строковый аргумент с `format: "route"`; backend-валидация форматов аргументов не отвергает это значение. Admin разрешает выбранный маршрут в итоговую строку до публикации snapshot, а runtime получает только эту строку: объект binding во внешний контракт фичи не передаётся.

#### Placement и provider packages

Есть два вида feature package. `placement` по-прежнему добавляется в slot страницы и имеет lifecycle root. `provider` в slot не добавляется и собственного lifecycle root не получает; это библиотека или capability, доступная только feature packages, которые объявили зависимость от неё. Provider попадает в build только как транзитивная зависимость placements этой страницы.

Manifest formatVersion 1 задаёт `kind`, обязательный `dependencies` (массив, в том числе пустой) и `engineApi: website-runtime-api/v1`. Для placement обязательны slots; у него нет `apiVersion`/`exports`, а runtime origins пусты. Provider обязан иметь пустые slots, непустые уникальные JS `exports`, SemVer `apiVersion` и `runtime.origins`; provider entry экспортирует только `createProvider`.

Каждый dependency задаёт `featureKey`, stable SemVer `range`, точный `apiVersion` и список импортируемых `exports`. Разрешённые range формы: точная версия, `^x.y.z`, `~x.y.z`, `>=x.y.z`, `<x.y.z`; wildcard и prerelease ranges не принимаются. Website проверяет provider kind, диапазон, API version, каждый export, циклы, конфликтующие ограничения и предел 128 пакетов. Перед ready snapshot он фиксирует отсортированный dependency lock с точными provider `feature_id`, version, package digest и API version. Изменение каталога после этого не меняет готовый snapshot; новая версия выбирается только при создании следующего child snapshot, сохраняя всё ещё совместимые записи родительского lock.

Во время prerender Worker получает только root placements и точный package closure из snapshot lock. Runtime импортирует пакет по feature key из этого immutable registry, один раз создаёт provider instance и передаёт placement только exports из его собственного dependency declaration. Provider-to-provider вызовы разрешены лишь по provider dependency declaration. Provider exports и package entries не становятся placements и не открывают произвольный доступ к package registry. Во время browser hydration используется тот же package registry, closure и сигнатуры.

UI kit реализуется как обычный provider: его методы создают/подключают DOM для каждого переданного placement root и не делят DOM между consumers. Public API provider использует только выданный runtime `publicFetch`; функция разрешает анонимные HTTPS GET/POST на exact origins своего manifest, допускает только Accept/Content-Type headers и строковое тело POST, всегда выставляет `credentials: omit`, `redirect: error`, `no-referrer`, CORS и `no-store`. Каждый вызов получает `AbortSignal` вызывающего placement. Отмена update/dispose распространяется на активный запрос.

Provider manifest объявляет сетевые возможности: точные `https` origins и типизированные контракты запросов/ответов. Runtime строит browser `connect-src` из same-origin и exact origins только закреплённых provider builds. Wildcard, credentials и произвольные origins запрещены. Значение path может поступать из опубликованной модели Content только как относительный путь под одним из объявленных origins; вводимые значения не могут менять origin.

Запросы и декодирование ответов выполняются browser-кодом фичи. Они могут использовать объявленные typed inputs, включая значения опубликованных Content records; feature code отвечает за сериализацию, проверку ответа и UI-состояния. `/content` редактирует значения записей; `/site` связывает поля модели с объявленными `dataInputs`, но не регистрирует origins и не настраивает path/query/body/header bindings. Manifest описывает контракт запроса и его модель данных; код фичи выполняет его.

Фича может получать сетевые функции через versioned exports явно объявленной provider-фичи, например `api`; обращения к произвольным фичам, их внутренним файлам, ambient globals или незафиксированному общему store запрещены. Provider может инкапсулировать запросы и framework-specific state, но runtime не требует Pinia, Vue или общего mutable store. Публичные методы provider принимают `AbortSignal` вызывающего placement первым аргументом `ProviderCallContext` и не возвращают результаты после отмены.

В manifest, аргументах и опубликованном Content запрещены secrets и credentials. Внешний вызов выполняется напрямую из браузера, зависит от CORS backend и не проходит через Website. Публичный runtime и prerender worker никогда не получают credentials. `context.signal` распространяется на запросы placement и вызванные им provider methods; отменённый запрос не должен менять DOM/state или блокировать соседние placements. При невалидном ответе feature показывает контролируемое состояние; внешний ответ не сохраняется как редакционный Content.

Prerender worker не имеет внешней сети и не выполняет browser-only API requests. Его HTML и cache identity не зависят от ответов, получаемых только после browser hydration. Значения Content для начальной серверной разметки учитываются обычными model/content revisions. Включение внешнего API-ответа в prerender не поддерживается этим ABI и потребует отдельного согласованного target-контракта.

Фича объявляет виды и значения по умолчанию design tokens в закреплённом manifest. Тема снапшота задаёт типизированные значения или ссылки на базовые токены того же вида. Website компилирует итоговые CSS custom properties `--feature-<featureKey>-<key>` в артефакт по [контракту темы](../design-tokens/spec.md). Значения общие для всех placements закреплённой фичи и не передаются отдельными полями `FeatureContext`.

System-wide `dataModel` and records are shared across the single logical system; translated Content records are separate locale-specific records linked by `translation_id`. Page snapshots contain placements and typed bindings to that model. Prerender receives the selected locale, locale-catalog revision, immutable trusted projections and includes all revisions/digests in build identity. A publication rebuilds only affected locale targets according to [SPEC-website-engine.md](../website-engine/spec.md) and [SPEC-router-engine.md](../router-engine/spec.md).

#### Media declarations

A media field declares `x-media` in its pinned feature manifest, in either the arguments schema or `dataInputs`. Supported profiles are `accept: image | raster-image | video | file`; optional `renditions` are allowed only for `raster-image`, with unique names, bounded positive `width`/`height` and `fit: contain | cover`. A `video` profile instead declares bounded `maxWidth`/`maxHeight` and a `poster` rendition. Unknown properties, invalid combinations and unbounded rendition counts are rejected before the feature version becomes ready. Profiles contain no command, executable, path, URL, filter expression or resource limit.

The editor submits the original Core file ID, manifest-bound placement/field identity and required `schema_kind` (`arguments` or `dataInputs`); Website resolves the profile from that area of the snapshot's exact feature version and rejects client-supplied profile overrides. `field_path` is an RFC 6901 JSON Pointer: each segment encodes `~` as `~0` and `/` as `~1`, and malformed escape sequences are rejected. For `arguments`, decoded segments address the argument schema; the literal `items` segment traverses an array schema. For `dataInputs`, the first decoded segment selects the exact input key and the remaining decoded segments must equal the declared field path. The input key is escaped as one pointer segment, while the declared field path retains its own pointer segmentation; implementations must compare decoded segments rather than split or rebuild an unescaped string. The editor waits until every declared output is ready before replacing the field's previous value. On processing error or cancellation the previous value remains unchanged. The original file remains the stored Content value and is never replaced by a derivative; prerender resolves only outputs matching canonical profile digest and processor version. Derivatives are immutable Core files in the original's FileSet memberships and inherit its current access groups; membership never grants access. See [SPEC-workers.md](../workers/spec.md) for worker retry and resource-isolation guarantees.

ZIP проверяются на build/export boundary. Импортёр не угадывает и не подменяет ABI. Website build создаёт HTML для initial paint; browser runtime вызывает `hydrate` поверх готовой разметки. UI-kit — обычная feature-provider, используемая через публичный runtime API и dependency lock; Admin fallback остаётся отдельной встроенной возможностью и не участвует в provider rollout страниц.

#### Проверяемые требования

- Проверить, что неизвестные ABI и некорректные/неполные lifecycle exports отклоняются до импорта сборки.
- Проверить media resolution с обязательным `schema_kind` для arguments/dataInputs, включая ключи и имена полей с `/` и `~`, декодирование RFC 6901 и отказ при ошибочном escaping или несовпадающей сегментации.
- Проверить `render` и `hydrate` на initial paint, сериализацию публичного context и изоляцию ошибок одного placement.
- Проверить конкурентные `update`, cancellation, timeout, dispose и замену placement без мутации DOM после отмены.
- Проверить фиксирование dependency version/digest/API version и отказ на циклах, неразрешённых диапазонах и конфликтующих provider versions.
- Проверить строгую проверку manifest origins, CSP `connect-src`, typed request/response contract и отсутствие credentials в публичных payloads.
- Проверить, что prerender не имеет внешней сети, а публикация system-wide Content инициирует rebuild с сохранением предыдущего готового artifact при сбое.
- Проверять поведение на применимых реальных features в disposable среде; не направлять QA-запросы на рабочие API или хранилища.

## Requirements

### Requirement: Универсальный ABI статических фич

Система MUST обеспечивать следующее поведение: Пакет отклоняется без попытки угадать сигнатуры. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Runtime получает feature с неизвестным ABI
- **THEN** Пакет отклоняется без попытки угадать сигнатуры
