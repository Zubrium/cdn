# Durable build workflow Website — согласованный контракт

Статус: документ описывает контракт durable build и текущую реализацию. Route-specific artifact, pinned inputs, child result recovery и per-target Router CAS проходили disposable Website integration в r82; это историческое evidence, не проверка текущего checkout. Startup recovery queued build прошёл application acceptance WEB-036/037/039 в r114. Production lifecycle/restart acceptance WEB-038 остаётся blocked: Docker Desktop/OrbStack недоступны, а Podman backend r115 завершился ошибкой `gvproxy`; QA stack не стартовал. Полная готовность продукта не заявляется: остальные acceptance-сценарии и блокеры перечислены в [acceptance ledger](../tests/qa/website-scenarios.json), [матрице](../tests/ACCEPTANCE-MATRIX.md) и [QA report](QA_REPORT.md).

## Контекст и доказательство нарушения

- `openspec/specs/workers/spec.md` требует, чтобы Website build оставался fail-closed, пока владелец workflow не может безопасно получить результат дочерней задачи.
- `WorkflowClient.Get` возвращает только `Workflow.Result` root task. `WorkflowControl` (Admin) намеренно скрывает task payload/result.
- Публикация `static-page-artifact/v1` создаётся дочерним `worker.prerender/render-page/v4`; без owner-scoped доступа к её result Website не может зафиксировать `BuildJob.ArtifactManifestFileID` и перевести job в `ready`.
- Пользователь разрешил минимальное изменение замороженного Core для устранения этого нарушения с обязательным regression-тестом.

## Решения

### 1. Core capability

- Добавляется owner-scoped метод чтения результата одной task в рамках workflow, принадлежащего вызвавшему компоненту: `WorkflowClient.GetTaskResult(ctx, workflowID, taskID)`.
- Владелец (owner engine ID, instance owner, config epoch) передаётся только из сконструированного `WorkflowClient`, никогда из запроса Admin или посетителя.
- Новый repository port узкий: возвращает нейтральный DTO (`TaskID`, `WorkflowID`, `Worker`, `State`, `Result`, `ErrorCode`) без engine-specific полей.
- Результат ограничен существующим лимитом task result; превышение — typed error. Admin `WorkflowControl` не получает доступа к результатам.
- Regression-тесты покрывают: success, чужой engine/instance/epoch, task из другого workflow, отсутствующий task, oversized result, отменённый context.

### 2. Persistence Website

- Job хранится в уже объявленном namespace `website/builds`, scope type `job`.
- Ключи: `build/<build_id>` и `idempotency/<sha256(snapshot_id + locale + pinned_input_digest + caller_idempotency_key)>`.
- Payload version отдельная от snapshot/feature record; index содержит `record_type`, `state`, `snapshot_id`.
- Переходы: `queued → resolving → prerendering → packaging → verifying → ready`; любая стадия может перейти в `failed` с machine-readable `error_code`.
- Каждый переход — CAS по точной revision. Concurrent stale transition — `ErrConflict`, без перезаписи состояния.
- Повтор того же idempotency key с тем же нормализованным input возвращает тот же job; другой input — conflict.

### 3. Workflow graph

- Root: зарегистрированная static-операция `engine.website/build-page/v3`; handler живёт в `engines/website/workflow` и регистрируется только `main`-композицией full-профиля. Operation ID и версию задаёт trusted `websiteapp.Config`, не HTTP-запрос.
- Root payload содержит immutable `trusted-build-input/v3` со всеми pin'нутыми ревизиями/диджестами, locale, route identity и точными revision/digest общей document shell. `ModuleBuildPlanResolver` сверяет готовые feature pins, package/lock digests, Core file metadata, опубликованные Content records/selections, модель и typed bindings; компилирует design-token CSS и закрепляет shell/font/logo/OG file references. `BuildSnapshot` сохраняет полный план и digest до Coordinator Start, а recovery повторно использует эти байты. Шрифты, логотип, OG, shell assets и feature assets передаются воркеру как закреплённые ссылки. Для `x-media` Website требует immutable готовый receipt по source checksum, profile digest и processor version; первичный URL проецируется в строковое поле, остальные варианты входят в placement-scoped `context.media`. Неподдержанные lookup bindings завершаются fail-closed. Handler строго валидирует полный DTO и строит `render-plan/v6`; shell tree, revision, digest и проверенные bytes входят в immutable plan. Неполный payload отклоняется до child task. Запрещённые поля (URL, host, команды, локальные/S3 paths, secrets) в DTO отсутствуют.
- Child: `worker.prerender/render-page/v4` с payload `{idempotency_key, plan, plan_digest, input_digest}`. Core создаёт `Task.ID` только при коммите root result, поэтому root публикует стабильный `prerender_emission_key = prerender:<build_id>`, а Website разрешает его через task graph доверенного `WorkflowClient` и затем закрепляет task ID в записи build. Результат child читается через owner-scoped `GetTaskResult`; root result не содержит engine-specific данных. Worker читает файлы через `LoadPlanInputs`, проверяет метаданные, хэш и размер и прерывает чтение при отмене. Node/Playwright runner выполняет `render` для placements. Опубликованный browser module подключает `hydrate` к готовым roots.
- Prerender остаётся изолированным worker; JavaScript `static-lifecycle` исполняется только там. Website не запускает браузер и не держит credential.

### 3.1 Recovery после рестарта

- `BuildSnapshot` сохраняет полный план до Coordinator Start. При старте full-профиля `websiteEngineComponent.ActivateAfterComponents` вызывается после Core final activation и сканирует все `queued` записи страницами по `MaxPageSize`.
- Recovery повторно отправляет сохранённый plan с `build/<build_id>` idempotency key. Content/Router projections и feature package inputs не разрешаются заново, а recovery не принимает пользовательский HTTP или session context.
- До запуска Website проверяет существование исходного snapshot, его `ready` state, revision и digest. Нарушение фиксируется как `snapshot_missing`, `snapshot_not_ready` или `snapshot_changed`; stale workflow не создаётся.
- Временная ошибка storage/Coordinator сохраняет `queued` state и прерывает final activation. После повторного запуска тот же idempotency key безопасно повторяет Coordinator Start. Профиль без включённого prerender recovery не запускает.

### 4. Входные данные build

- `snapshot_id`, snapshot revision/digest, system-model revision/digest, `locale`, `locale_catalog_revision`, content publication revision, locale selection digest, feature package digest, dependency lock digest, runtime ABI/APIVersion и вычисленный `input_digest`.
- Запрещены: route, URL, host, visitor-selected target, record values, произвольные command/executable, S3 paths, секреты.
- Stale input (любая из закреплённых ревизий изменилась) отклоняется до запуска prerender и не активирует результат.

### 5. Artifact и активация

- Артефактный контракт — `prerender-artifact/v1` (`prerender-result/v1`, `website.build-result/v1`) с одним документом и проверенными assets; worker записывает документы и assets в Core и сохраняет manifest после записи всех файлов.
- `ArtifactManifestFileID` фиксируется в job только после успешной проверки checksum/content type/size и manifest-связи с полным trusted input digest.
- Router activation — отдельный outer orchestration с per-target `(route, locale)` CAS; Website самой активации не выполняет.
- Ошибка, timeout, cancellation или несовпадение digest сохраняют предыдущий активный artifact и не оставляют частично готовый job.

### 6. Права и fail-closed

- `BuildSnapshot`: website write grant + coordinator write grant; `GetBuild`: website read grant.
- Service credentials и session создаются trusted composition, не из request context.
- Если workflow/files/capabilities не инъектированы профилем, `BuildSnapshot`/`GetBuild` остаются fail-closed с typed `ErrUnavailable`.
- Вне full-профиля (`router`, `devfixtures`, Profile Core) root handler не регистрируется, `BuildWorkflow` не инъектируется, а prerender остаётся fail-closed.

### 7. Фактическая композиция

- `main/internal/composition/website_component.go` создаёт scoped DataBus clients для Core files и workflow; `websiteBuildWorkflowClient` вызывает типизированные операции запуска и owner-scoped чтения результатов через composition.
- `websiteEngineComponent.ActivateAfterComponents` восстанавливает queued builds только после запуска Coordinator Core; этот lifecycle hook не добавляет HTTP operation и действует только в full-профиле с включённым prerender.
- `main/internal/composition/worker_handlers_full.go` регистрирует `engine.website/build-page/v3`, реальные configured handlers для `worker.archive`, `worker.media`, `worker.prerender`; без доверенной конфигурации handle остаётся fail-closed.
- Locale catalog resolver получает только доверенный service context Content через `contentEngineComponent.Activate`; контекст посетителя не передаётся. Для locale вне зарегистрированного каталога build fail-closed.
- `main/internal/composition/website_build_input.go` собирает полный trusted input через late-bound Content capability; HTTP-запрос не может выбрать catalog revision, publication revision, feature pin или render document.
- Prerender читает закреплённые файлы и записывает результат через scoped Core capabilities. Worker сверяет MIME, размер и SHA-256, запускает фиксированный Node/Playwright runner в контейнере и собирает документ с готовой разметкой и модулем hydration. Образ и условия запуска описаны в [инструкции воркера](../workers/prerender/image/README.md).
- `websiteBuildRouteEnabledFor` разрешает durable build capability только при выборе Core, Website, Content, Router и `worker.prerender`, установленном `Prerender.Enabled` и full build tag. Тот же флаг управляет injection build clients и final-activation recovery; частичный профиль не запускает незарегистрированную операцию.

## Acceptance-связь

- `WEB-020` — locale-bound full trusted input digest, `render-plan/v6`, route-scoped media, exact global shell revision/digest/assets, sandbox, stale result и Core-only artifact verification. **Historical PASS** на checkout r82; это предшествует shell implementation на текущей ветке. WEB-031 и WEB-032 прошли как точные subtests того production prerender acceptance. Evidence: [Website integration](../output/e2e/codex-mvp-r82/website-integration.log), [resource inventory](../output/readiness-current-261202-design-codex-mvp-r77/db-integration-r82-preflight.md).
- `WEB-036/037/039` — unit acceptance startup recovery, immutable plan replay через `MaxPageSize=1`, snapshot missing/not-ready/revision change, cancellation и Coordinator outage с повтором сохранённого payload. Текущие результаты и ограничение disposable full-profile проверки указаны в [QA report](QA_REPORT.md) и [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
- `WEB-021` — rebuild fan-out, независимые Router target CAS, retry только failed и stale protection. **Историческое PASS r82**; WEB-033 проверил route-specific artifacts и отказ устаревшего CAS. В current-checkout r115 оба integration сценария остаются `not_run`. Evidence: [Website integration](../output/e2e/codex-mvp-r82/website-integration.log).
- `WEB-030` — production markup и hydration для реального feature ZIP. **Историческое PASS r81** в disposable full profile; current-checkout browser E2E остаётся `not_run`. Evidence: [Playwright](../output/e2e/codex-mvp-r81/playwright.log).
- `WEB-014`, `WEB-026` — валидация artifact manifest и trusted file metadata.
- `WEB-010` — отсутствие route/URL/host/record values в structural/build DTO.
- Новый Core regression test — владелец видит result child task, посторонний components/networks — нет.

## Ограничения, которые не снимаются этим решением

- Исторические r81/r82 сценарии подтвердили работу на реальном ZIP, production Router CAS, hydration и сохранение прежнего artifact при отказе; они не считаются current-checkout acceptance. Остаются другие незакрытые Website, Content, Forms, Coordinator и Observability input/result scenarios; их знаменатели и текущие статусы ведутся в acceptance matrix и QA report.
- Disposable PostgreSQL/S3 обязательны для записывающей integration-приёмки; unit/contract checks их не заменяют. Статические проверки Go-модулей и main full-профиля прошли, но это не означает, что весь acceptance denominator системы закрыт.
- Core API расширяется только в описанной owner-scoped части; общий доступ к task payload/results не открывается. SQL-путь `GetTaskResult` прошёл исторический disposable integration-прогон `CORE-001` в r105; current-checkout r115 scenario остаётся `not_run`.
