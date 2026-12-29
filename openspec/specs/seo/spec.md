## Purpose

Определяет действующие требования и границы контракта «SEO, browser prerender и системные страницы».

## Детальные требования

### SEO, browser prerender и системные страницы

#### Metadata и индексация

Системные и страничные metadata хранятся в payload snapshot: language, `noIndex`, title, description, Open Graph media и page-level overrides. Snapshot не хранит домен, canonical origin или абсолютный публичный URL. Домен, canonical URL, redirects, `robots.txt` и абсолютные sitemap URLs принадлежат внешнему proxy/deployer. Website и Router не читают `Host` или forwarded-host заголовки для построения URL.

Назначенный snapshot — источник metadata публичного runtime для статического route. Индексация разрешена только при согласии политики индексации и metadata сайта/страницы. Preview не является контролем доступа: приватный preview закрывается gateway/auth.

Пустой объект metadata означает отсутствие overrides. При сборке заголовок берётся из имени страницы. Заполненный объект metadata использует `formatVersion: 1`.

Public runtime/data responses use `X-Robots-Tag: noindex`; this does not prevent loading them as page data. Proxy generates `robots.txt` and a sitemap only from its explicit domain-to-path configuration and the deployer's chosen canonical domain. Router paths are the only application routing input. `robots.txt` is not access control and does not remove URLs from a search index.

Query-варианты индексируемой страницы получают `noindex,follow`. Preview, query-варианты, ошибки и core fallback не должны становиться индексируемым или shared-cache содержимым.

#### Sitemap и detail metadata

Sitemap содержит только индексируемые и реально разрешаемые статические routes и detail URLs опубликованных записей. Он исключает дубли, query-варианты, отсутствующие записи и страницы, назначенные в `systemPages`. Произвольные regex-маршруты не угадываются; для неперечисляемых маршрутов возвращается диагностика. Каждый URL повторно проверяется runtime router.

Detail route lookup использует уникальное поле из `dataInputs` binding. Для `record` input можно задать один `detailSEO` mapping: `titleFieldId`, `descriptionFieldId`, `ogTitleFieldId`, `ogDescriptionFieldId` и `ogImageFieldId`. Текстовые значения используют поля `text` или `longText`, изображение — `media`. Mapping настраивается в `/site`; значения редактируются в `/content`.

Runtime строит detail metadata только из опубликованных значений выбранной записи. Пустые или отсутствующие значения наследуют page/system SEO. Если отдельные OG title/description не заданы, они следуют за динамическими title/description. OG image публикуется только при доступности публичного файла и выдаётся по относительному path; домен не встраивается в snapshot или HTML. Устаревший `fieldId` блокирует structural save; неизвестный detail lookup возвращает 404. Draft values, submissions и private media не попадают в public HTML или cache.

Browser prerender и `/api/runtime` используют одинаковую итоговую `RuntimeComposition.Metadata`. Metadata и разрешённое содержимое placements входят в document cache identity, authoritative инвалидация которого определяется [SPEC-caching.md](../caching/spec.md). Draft save не меняет публичное представление; публикация и restore обновляют `contentRevision`.

Sitemap construction and its URL-count/byte limits are owned by the external proxy configuration. Application caches never key a response by domain; Router route cache identity is path and method only. The proxy must preserve origin `no-store`, ETag, and `Vary` semantics as described in [SPEC-caching.md](../caching/spec.md).

#### HTTP cache и статусы документов

Индексируемый ответ со статусом 200 и полностью разрешённым `CacheKey` использует `Cache-Control: no-store` и strong ETag; иные значения допустимы только из allowlist [SPEC-caching.md](../caching/spec.md). Origin повторно разрешает runtime composition перед обработкой validators; 304 не должен скрывать публикацию, смену snapshot assignment, metadata или feature build. GET/HEAD учитывают списки validators, `*` и weak comparison согласно HTTP.

Query-варианты, noindex, ошибки, неготовый сайт и failed prerender fallback выдают `Cache-Control: no-store` без ETag. Shared cache не получает TTL, способный скрыть изменение между origin revalidations. Внешний caching proxy/CDN задаётся deployer, но обязан сохранять `no-store`, ETag и `Vary` origin согласно [SPEC-caching.md](../caching/spec.md).

Неизвестный URL или detail lookup возвращает 404; отсутствие назначенного snapshot — встроенную страницу 503 с `noindex`; ошибка runtime — 500. `catchAll` сам по себе возвращает 200. Если его page назначена в `systemPages["404"]`, совпавший запрос сохраняет содержимое override, но получает 404 и `noindex,nofollow`. Имя страницы и feature не меняют HTTP status. System pages исключены из sitemap.

#### Browser prerender worker

Worker запускает отдельный Node/Playwright процесс без shell и использует непостоянный browser context без cookies и credentials. Пути Node, Playwright и browser executable, concurrency, queue, timeouts, retries, viewport, HTML limit, cache limits и JS heap задаются конфигурацией; скрытые runtime defaults не добавляются.

Browser получает документ и assets из закреплённого плана через внутреннее перехватывание запросов без сетевого listener. Внешняя сеть, admin endpoints, service workers, WebSocket и изменяющие методы недоступны. Chromium запускается с sandbox. При отказе контейнера или feature render артефакт не активируется, Router сохраняет прежнюю выдачу.

HTML содержит готовую разметку и inert JSON bootstrap. Публичный runtime подключает `hydrate` к тем же placement roots. Подробный протокол описан в [спецификации server rendering](../public-server-rendering/spec.md).

HTML cache локален для процесса, ограничен конфигурацией и использует resolved identity: snapshot, content revision, structural digest, metadata, normalized path и эффективный результат route/argument/data resolution. Этот кэш является process-local подчинённым кэшем [SPEC-caching.md](../caching/spec.md): он не заменяет Core byte/metadata cache и Router manifest/route cache и не имеет межпроцессного shared состояния. Сырая query string не является cache key: неиспользуемые параметры и порядок независимых query keys не создают отдельные entries; порядок повторных значений array arguments сохраняется. Cache misses с одинаковой identity объединяются; вытеснение использует LRU. Ошибки не кешируются. Каждая генерация повторно сверяет snapshot/content identity до сохранения результата и отклоняет изменившееся состояние.

Worker failure diagnostics ограничены безопасными кодами стадий и ошибок; URL, query, cache keys, HTML, stderr и данные посетителей не записываются. Общий timeout завершает группу worker-процессов. Повтор разрешён только для сбоя до создания browser context, в пределах настроенного общего timeout и исходного queue slot; ошибки страницы и запреты запросов автоматически не повторяются.

#### Системные страницы

Администратор выбирает system pages из страниц хотя бы с одним static route. Назначение хранится в snapshot `config.systemPages` и сохраняется обычным structural save. Перед удалением назначенной страницы назначение снимается. Если выбранная страница удалена или стала динамической, редактор показывает предупреждение, а runtime использует встроенный fallback.

Для route без назначенного snapshot всегда используется встроенная 503-страница; её нельзя назначить через startup config или snapshot. Отдельное публичное состояние 403 не заявляется, пока runtime не определяет согласованный источник такого запрета.

#### Acceptance criteria

- Проверить отсутствие доменно-зависимого canonical в application, language, title/description/OG escaping, отсутствие дублирующихся head tags и согласованность metadata между HTML и `/api/runtime`.
- Проверить SEO metadata, robots/sitemap и canonical URLs на внешнем proxy с disposable domain mapping; проверить, что application snapshots, route API, cache keys и rendered HTML не сохраняют/не выбирают domain.
- Подтвердить, что drafts не меняют public HTML, ETag или sitemap, а publish/restore обновляют корректные представления и инвалидируют кэши по CAS/revision из [SPEC-caching.md](../caching/spec.md).
- Проверить HTTP validators, HEAD, 304, ошибки/no-store, allowlist `Cache-Control`, `Vary` для locale и сжатия, а также отсутствие validators у failed prerender fallback.
- Проверить worker sandbox, сетевые и method ограничения, queue/timeouts, отказ/восстановление, coalescing и bounded-ограничения кэша и отсутствие чувствительных данных в diagnostics.
- На disposable среде проверить актуальные feature ZIP, prerender HTML, гидратацию, no-JS содержимое и отсутствие browser errors для главной, каталога, detail, формы и system pages.
- Проверки запускать только на изолированных disposable ресурсах. Результаты, ограничения и незакрытые сценарии фиксировать в [QA_REPORT.md](../../../docs/QA_REPORT.md) и [TODO](../../../docs/TODO-admin-snapshots-content-files.md); этот документ сам по себе не подтверждает прохождение acceptance.

## Requirements

### Requirement: SEO, browser prerender и системные страницы

Система MUST обеспечивать следующее поведение: SEO metadata и статус документа соответствуют опубликованной странице. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Маршрут включён в публичную карту сайта
- **THEN** SEO metadata и статус документа соответствуют опубликованной странице
