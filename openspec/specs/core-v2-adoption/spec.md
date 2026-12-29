## Purpose

Определяет действующие требования и границы контракта «Подключение Core v2».

## Детальные требования

### Подключение Core v2

CDN использует опубликованный модуль `github.com/Zubrium/core/v2` через
`presentation`. Core остаётся единственным владельцем SQL, файлов и кеша.
Композиция выдаёт scoped capabilities через существующий DataBus. Core не
получает политики CDN, HTTP или пользовательские параметры телеметрии.

#### Конфигурация

`core.session_renew_interval` обязателен, положителен и меньше
`core.session_idle_ttl`. Persistent-сессия проверяется в авторитетном
хранилище при каждом использовании. До интервала SQL-запись продления не
выполняется. Абсолютный срок неизменен.

`core.concurrency.resources` задаёт общий предел SQL и три класса
`critical`, `interactive`, `background`. У каждого класса обязательны
`max_concurrent`, `reserved`, `queue`, `wait`. Critical и Interactive
имеют положительный резерв. Background получает резерв или доступ к общим
слотам. Для PostgreSQL один дополнительный connection выделяется LISTEN.
SQLite планирует единственный writer по тем же очередям. Ожидание ограничено
контекстом и `wait`. Переполнение возвращает overload и HTTP 503. Внутренние
операции продления lease, fencing и completion используют Critical, обычные
запросы Interactive, фоновые проверки и maintenance Background.

Режимы данных и сессий задаются композицией явно. Все durable namespaces и
пользовательские сессии остаются persistent. Старые форматы и миграции Core
не открываются новым runtime. Для чистого запуска требуется новая пустая БД
и отдельное файловое хранилище. Старую БД нельзя автоматически удалять или
преобразовывать. Перенос между СУБД разрешён только внутри одного поколения.

#### Приёмка

Проверяются конфигурация без обязательных полей, превышение бюджета, точная
граница продления, отзыв и недоступность БД, восстановление lease при
перегрузке и рестарте, cookie/CSRF/Origin, шесть комбинаций СУБД и хранилищ.
Проверка с локальной заменой Go-модуля служит разработке. Release проверяется
с опубликованным закреплённым кандидатом без replace.

#### Карта вызовов Runtime

Входом остаётся `presentation.Start`. В таблице приведены пути от Runtime
для перехода с v1.4.0-rc.6 на v2.0.1. Имена файлов относятся к
`main/internal/composition`. Старые методы перечислены для сверки исходников.

| Вызовы v1 | Путь v2 | Потребитель |
| --- | --- | --- |
| Authenticate, CurrentPrincipal | Identity() с теми же методами | loader_core_adapter.go получает principal из Authenticate |
| CreateSession, AuthenticateSession, RevokeSession | Sessions(), создание с SessionPersistent | admin_core_adapter.go, core_session_adapter.go |
| Управление пользователями, credentials и группами | IdentityAdmin() | admin_core_adapter.go |
| Создание, чтение, диапазоны, удаление файлов, группы и FileSet | Files() | loader_core_adapter.go |
| ListFiles, SearchFiles, UpdateFile | Files().SearchFiles с явными фильтрами, Files().UpdateFileWithContentType с ревизией | loader_core_adapter.go |
| PutStagedObject, ReadStagedObject, DeleteStagedObject | StagedFiles() | loader_core_adapter.go использует PurgeStagedObject для внутренней очистки |
| RegisterDataModule | Data().RegisterDataModule | module_data_bus.go |
| StartCoordinator, ActivateCoordinator, StopCoordinator | Coordinator().Start, Activate, Stop | components.go |
| CoordinatorStartupReady, CoordinatorReady, CoordinatorErrors | Coordinator().CheckStartup, Ready, Errors | components.go |
| NewWorkflowClient, NewWorkflowControl | Coordinator().WorkflowClient, WorkflowControl | workflow_operations.go |

Ошибки всего Runtime читаются через `Errors()` отдельно от ошибок Coordinator.
`Close` и `CloseContext` завершают Runtime. При обработке workflow
`ErrCoordinatorNotReady` и `ErrUnavailable` отображаются в
`contracts.ErrWorkflowUnavailable` с сохранением причины. При неизвестном
результате записи повтор допустим только с гарантией идемпотентности.

## Requirements

### Requirement: Подключение Core v2

Система MUST обеспечивать следующее поведение: Композиция использует закреплённый публичный API Core и явные настройки. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** CDN запускает профиль с Core v2
- **THEN** Композиция использует закреплённый публичный API Core и явные настройки
