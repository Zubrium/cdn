# Архитектура Website Engine

Схема показывает основные компоненты и направление продуктовых операций на
основании текущей композиции. Она не является доказательством готовности всех
сценариев. Целевые границы определяются [архитектурой Core](https://github.com/Zubrium/core/blob/v1.2.0/spec/SPEC-core-architecture.md)
и [спецификацией модульной платформы](../openspec/specs/modular-platform/spec.md).

```mermaid
flowchart TD
    Operator[Оператор] --> Crico[Crico HCL]
    Crico --> RPC[Configuration RPC mTLS]
    RPC --> Bus[Process-local DataBus в main]
    Visitor[Посетитель] --> Proxy[Внешний proxy] --> RouterHTTP[Public Router]
    RouterHTTP --> Bus
    Bus --> Website[Website]
    Bus --> Content[Content]
    Bus --> Forms[Forms]
    Bus --> Loader[Loader]
    Bus --> Router[Router]
    Bus --> Core[Core capabilities]
    Bus --> Orchestration[Publication / retirement]
    Orchestration --> Coordinator[Core Coordinator]
    Coordinator --> Tasks[Задачи выбранных profiles]
    Tasks --> Bus
    Tasks --> Workers[Prerender / Media / Archive]
    Workers --> Bus
    Core --> Database[(PostgreSQL / SQLite / MariaDB)]
    Core --> Objects[(S3 / FS и файловый cache)]
    Coordinator --> Database
```

`main/` собирает выбранный статический profile, регистрирует компоненты и их
разрешённые операции. `pkg/contracts` содержит общие типизированные контракты;
стрелки на схеме обозначают назначение операций и зависимостей, а не гарантируют
способ каждого отдельного вызова в реализации. HTTP-клиент не выбирает operation
ID. Передача больших файлов выполняется через scoped stream capability; JSON
envelope не предназначен для file bodies. Внутренние вызовы внутри одного модуля
могут быть прямыми. Проверка соответствия межмодульных границ остаётся частью
приёмки.

Core владеет выбранной базой, хранилищем S3 или FS и общим файловым cache. Engine records размещаются
в `data.records` в namespace владельца; identity scope задаёт композиция.
Coordinator хранит долговечные workflow и задачи. DataBus является локальным
транспортом процесса и сам не предоставляет долговечность.

## Публикация и вывод страницы из эксплуатации

```mermaid
flowchart TD
    Content[Content publication и durable intent] --> PubRoot[Coordinator: publication root]
    PubRoot --> Build[Website build по закреплённым входам]
    Build --> Render[Prerender и Core artifact]
    Render --> Activate[Router CAS для route и locale]
    Activate --> PubFinal[Итог по всем целям]
    Retirement[Configuration: retirement и ревизия страницы] --> RetRoot[Coordinator: retirement root]
    RetRoot --> Withdraw[Router CAS withdrawal каждой route]
    Withdraw --> RetFinal[Website: завершение retirement]
```

Website владеет страницами, snapshots и структурными bindings. Content владеет
редакционными записями и публикациями, Router — связью адреса с artifact.
Router слушает один настроенный публичный адрес и использует общий реестр
маршрутов. Новая установка использует системную область хранения. Checkout
не выполняет перенос устаревших Router scope и не удаляет записи при старте.

Схема отражает порядок задач. Core Coordinator хранит зависимости между
эмиссиями. Задачи publication и retirement обращаются к Website и Router
через типизированные операции DataBus, зарегистрированные статическим
профилем. Отдельный внутренний DTO передаёт locale revision для Router CAS.
Обработчики сохраняют результат каждой цели. Ожидаемый отказ цели оставляет
остальные задачи активными. Повтор запускает отдельную durable attempt для
незавершённых целей, сохраняя исходный run или job ID.
Retirement переводит страницу в `retired` после успешного удаления всех
зарегистрированных маршрутов.

Production prerender получает `render-plan/v6` с закреплёнными snapshot,
locale, Content revision, ревизией и digest общей document shell, путём Router
и файлами Core. Website хранит байты плана в версии 4 записи сборки.
Coordinator запускает `build-page/v3`, который передаёт задачу
`render-page/v4`. Worker читает файлы через scoped Core bus,
запускает Chromium с sandbox и пишет проверенные immutable files. Manifest
записывается после всех файлов. Router меняет цель отдельным CAS для пары
route и locale.

```mermaid
flowchart LR
    Plan[Website: route, locale, snapshot и Content pin] --> Queue[Core Coordinator]
    Queue --> Worker[Prerender worker]
    Files[(Core files)] -- checked streams --> Worker
    Worker --> Chrome[Chromium без внешней сети]
    Chrome -- ready markup --> Worker
    Worker -- HTML, assets и manifest --> Files
    Files --> Verify[Publication: проверка manifest]
    Verify --> Router[Router CAS]
    Router --> Browser[Browser: готовый HTML и hydrate]
```

## Результаты приёмки

Таблица показывает долю текущих `pass` по acceptance ledger r118. `not_run` и
`blocked` остаются в полном знаменателе и уменьшают готовность. Это не оценка
statement coverage; статические проверки приведены отдельно в [QA-отчёте](QA_REPORT.md).

| Acceptance группа | Pass / всего | Not run | Blocked | Готовность |
| --- | ---: | ---: | ---: | ---: |
| Website | 28/39 | 10 | 1 | 71,8% |
| Coordinator | 10/31 | 21 | 0 | 32,3% |
| Full-profile E2E | 0/13 | 13 | 0 | 0% |
| Forms | 10/15 | 5 | 0 | 66,7% |
| Observability | 8/10 | 0 | 2 | 80% |
| Cache | 13/15 | 1 | 1 | 86,7% |
| Concurrency | 11/12 | 1 | 0 | 91,7% |
| Content | 4/5 | 1 | 0 | 80% |
| Loader | 4/5 | 1 | 0 | 80% |
| Core | 0/1 | 1 | 0 | 0% |
| Design | 0/1 | 1 | 0 | 0% |
| **Всего** | **90/144** | **50** | **4** | **62,50%** |

Отдельный Router path-only знаменатель `ROUTER-PATH-001..006` составляет 2/6:
две локальные проверки прошли, четыре связанные E2E-проверки остаются `not_run`.
Эти четыре E2E ID уже входят в общую таблицу и повторно не прибавляются.

Отдельно r118 static CI прошёл 92/92 gates: все 21 Go-модуль прошёл `test`,
Проверки текущего headless-профиля и их ограничения приведены в [QA report](QA_REPORT.md). Ни один
static pass не заменяет открытые browser/PostgreSQL/S3 сценарии.
