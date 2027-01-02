## Purpose

Определяет действующие требования и границы контракта «Engine and Presentation API contracts».

## Детальные требования

### Engine and Presentation API contracts

Runtime uses the public Router, private health and readiness endpoints, and the dedicated mTLS Configuration RPC. Crico manages product resources through registered typed configuration contracts. Admin HTTP and SPA are absent. The full profile registers Website, Content and Forms. Development fixtures remain explicit. Verification evidence and limitations are recorded in [QA_REPORT.md](../../../docs/QA_REPORT.md).

The Content contract is locale-global for records/drafts/publications/history and page-ID-scoped for editorial placement selections. Website owns the data-model schema; Content receives it only as a trusted read-only projection. Global Content APIs never require a page or snapshot ID. Page-selection APIs identify the stable page ID and use the latest ready snapshot only to validate the current placements. Snapshot forks remain structural Website operations; they neither create a Content workspace nor copy/reset selection state. A single locale publication captures all records and all page selections atomically, then starts one durable locale delivery workflow. Disappeared placement IDs remain preserved as inactive orphans and become active again if the same ID returns. The logical system has one Router listener and no branch dimension; delivery acknowledgement is system-wide while route/locale activation outcomes are tracked independently.

#### Runtime profiles

The Router profile registers Core, Coordinator, Loader, Router and the public
Router listener. The full profile also registers Website, Content, Forms and
their workers. Configuration RPC uses a separate mTLS listener. The
development-fixtures profile is selected explicitly.
Request and pagination limits are explicit startup settings. Verification
results are maintained in the [QA report](../../../docs/QA_REPORT.md).

#### Target composition root and message bus

`main/` owns the static composition root and a process-local synchronous request/response bus. Every runtime interaction between registered components—including Presentation ingress to its owning operation, Router operations to Loader/Forms, engines/workers to Core capabilities, and Coordinator calls—crosses that bus. Calls inside one module remain direct. The wire boundary is a shared JSON envelope (`operation_id`, `version`, `payload`) resolved only against the static operation allowlist compiled into the selected profile; each owner decodes the payload into its typed contract and applies operation-specific validation. HTTP routes remain public ingress and always select their operation server-side; clients cannot submit a bus envelope or select operation IDs. Large file bodies use a scoped stream capability, not JSON encoding. Core adapters in `main` call only `core/v3/presentation/lib`; durable workflow state, retries, leases, fencing and restart recovery remain in Core Coordinator.

| Module | Owns | Core access |
| --- | --- | --- |
| `core` | Identities, credentials, direct group assignments, immutable files, FileSets, object storage, caches, Atlas schema, scoped engine data and Coordinator | Owns relational and object storage |
| `engines/loader` | Resumable upload workflow and file-library use cases | Loader identity, file/staging and `loader` data operations via scoped bus contracts |
| `engines/website` | Feature catalog/import, snapshots, builds, prerender, media jobs | Service identity, files/FileSets and `website` data operations via scoped bus contracts |
| `engines/router` | Explicit route mappings and public delivery | Settings identity, route data and configured Router file operations via scoped bus contracts |
| `engines/content` | Locale-scoped record drafts/publications and history; page-ID-and-locale-scoped order and placement selections; model schema and structural bindings are read-only Website projections | `content` data operations via scoped bus contracts |
| `engines/forms` | Form schemas and submissions | `forms` data operations via scoped bus contracts |
| `main/internal/composition` | Configuration RPC and product resource adapters | Typed operations through the bus, with current grants and revision checks |
| `presentation/router` | Public delivery adapters, registered operation catalog and Loader-backed upload | Server-selected Router/Loader/Forms operations through the bus; file bodies through scoped streams |

The composition root registers engines and their operation inventory. Each engine exposes one aggregate typed Go facade in its `presentation` package. The facade composes feature contracts; it does not expose a database handle or accept an engine/module identifier from requests. Engines keep feature-specific models, application services, repositories, and `pkg` contracts under `engines/<name>/features/<feature>/`.

#### Request paths and trust boundaries

```mermaid
flowchart LR
    Operator[Crico HCL] --> RPC[Configuration RPC mTLS]
    RPC --> Bus[Typed process-local bus]
    Visitor[Public client] --> HTTP[Public Router]
    HTTP --> Bus
    Bus --> Website[Website]
    Bus --> Router[Router]
    Bus --> Loader[Loader]
    Bus --> Content[Content]
    Bus --> Forms[Forms]
    Bus --> Core[Core capabilities]
```

There are no engine-to-engine network APIs. Website builds and returns a ready `static-page-artifact/v1` manifest for one locale-bound input digest; durable publication orchestration uses the registered Router operation to independently CAS-activate each configured `(route, locale)` target. Router owns public route topology and locale-to-artifact mappings. The Website build API produces artifacts. Route creation, deletion and address configuration belong to Router. Composition registers typed public operations from the selected build profile; Router never loads dynamic handlers or calls engines over the network. Public delivery/dispatch uses only an explicitly configured target: one Core file, locale-mapped `static-page-artifact/v1` manifests, or a registered operation. A public upload operation routes bytes through Loader and uses its server-configured destination and limits.

#### Core capabilities

Core gives composition code narrow interfaces rather than `*Runtime`, `*sql.DB`, a DSN, or S3 clients:

- identity capability authenticates an existing Core credential; the separate session capability creates, authenticates, revokes and cleans up generic credential-bound sessions and returns the current principal summary;
- file capability reads, creates, updates metadata, changes group/FileSet membership, and deletes through Core authorization on every call;
- Loader additionally receives staging and upload-request lookup operations;
- each engine receives one module-data store bound to its registered `module_id` and declared namespaces;
- File capabilities do not include principal, credential, or access-assignment mutations.

Core remains the source of truth for permissions and file bytes. A FileSet is a search index only. Workers use their own configured service credentials and are subject to the same direct group assignments and current Core checks as other principals. Permission revocation or a failed freshness check denies access.

##### Session boundary

Core sessions are generic revocable sessions for using one specific credential. Core stores only the token digest, the linked `credential_id`, the authenticated principal relationship, expiry and revocation state. Core exposes create, authenticate, revoke and cleanup through its typed session capability; it does not know whether a caller is a browser, service, or another client and does not set or parse cookies, CSRF tokens, or HTTP `Origin` headers.

HTTP session transport belongs to Presentation. Public form cookies are host-only, HttpOnly and SameSite=Strict with explicit Secure policy. Requests carrying browser session credentials require exact Origin and CSRF validation for state changes. Cookie and Bearer credentials in one request are rejected as ambiguous.

##### Configuration transport

The Configuration RPC is private and mutually authenticated. It exposes registered typed resource descriptors and reconciliation operations to trusted clients. Product adapters enforce their group permissions and revisions. No Admin HTTP endpoints or notification stream are mounted.

##### Development fixtures

`profiles/development-fixtures.yaml` is an explicit development-only build profile. It mounts synthetic Website, Content, and Forms read APIs behind the same Core identity/session and group authorization checks. Fixture mutations return an unavailable error and never claim persistence. Responses from those adapters use `X-Zubrium-Data-Mode: synthetic` and `Cache-Control: no-store`; the session endpoint also emits the mode marker so the Admin can show a warning before the user opens a fixture-backed page. The Admin warning states that Website, Content, and Forms data are demonstration data and edits are not saved. Core identity and File API remain Core-backed; the warning is scoped to those three engine datasets. A production profile cannot opt into the fixture implementation accidentally.

#### API responsibilities

- **File API** owns the existing `/api/files/**` HTTP contract and delegates upload sessions, file metadata, group membership, and FileSets to Loader. It never calls Core directly.
- **Website API** accepts the ID of a source ZIP already uploaded through File API. It does not accept file bytes, Loader session IDs, paths, Core namespace names, or module IDs. It creates durable import work and exposes system-scoped pages and snapshots keyed by `page_id`, locale-bound builds and manifest-derived media jobs. Page retirement durably withdraws registered Router targets while retaining page/history data; it never deletes routes or files directly. Snapshots contain page structure and typed bindings. Website creates a version FileSet under its configured management access group; callers do not supply a target FileSet ID.
- **Content API** receives separate, read-only, versioned `ContentModelProjection` and optional `PagePlacementProjection` values from trusted outer Presentation/composition; projections are never taken from client request bodies. The system projection carries Website model revision/digest and locale catalog revision/default/locales; the page projection carries the selected page ID and latest ready snapshot revision/digest with placements/bindings. Content stores translation-linked records, drafts, publication and history globally per locale, while selections/order use stable `(page_id, locale, placement_id, input_key)` identity. Snapshot IDs validate the current structure and build inputs; they are not selection keys. A composed workspace can expose both scopes, but Content validates each projection and scope independently and never calls Website. Projection digests canonicalize JSON object key order so durable `jsonb` workflow round-trips preserve integrity; array order remains significant. The server-only snapshot scope for a page-selection operation is carried in its typed DataBus envelope separately from the browser request DTO. Media profiles are resolved server-side from the exact pinned feature manifest; the Admin identifies `schema_kind` as `arguments` or `dataInputs`. Missing translations are not resolved from another locale.
- **Router Settings** validates route targets and revisions through the product configuration adapter. The compiled public-operation catalog bounds upload methods, request sizes and MIME types. Targets are explicit Core files, static artifacts or registered operations.
- **Router Delivery API** is anonymous only for explicitly configured routes. It resolves no Core object or operation from arbitrary visitor input and invokes only a registered typed operation or streams the configured file/validated `static-page-artifact/v1` document. Artifact assets are addressable only within the same configured route and unknown paths return 404; no artifact fallback is used. Upload bytes go through that operation to Loader, never directly to S3/Core storage. A public file download is a distinct exact-path GET/HEAD route bound to one configured `file_id`; it never resolves an ID or FileSet from visitor input.
- **`public.form-upload`** is a standalone Router/Loader operation; it does not require Forms. Its route config explicitly enables anonymous upload, fixes the access group and optional FileSet, sets byte/type limits, and cannot be overridden by visitor input. For a form-bound upload the config additionally carries a nested `form: {enabled, form_id, schema_version}` pinned to a global schema and requires a FileSet; `public.form-session` and `public.form-submit` use the same binding as flat fields. Snapshot-scoped bindings are rejected. It requires idempotency, stages in a private directory, verifies size/SHA-256 before Loader writes, and returns the created Core `file_id`. A FileSet remains an index, not an access grant. Router has no request-rate limiter. Keep any publicly reachable Router listener private behind an external proxy; selecting, configuring, and operating the proxy and its admission policy belongs to the deployer, outside this repository.

HTTP route names and JSON field casing are defined by the owning Presentation module. The typed Go contracts are the engine boundary; HTTP DTOs must be adapted rather than reused as domain models.

JSON request bodies accepted by HTTP Presentation handlers use one shared strict decoder: exactly one `Content-Type: application/json` value, a configured byte limit, valid UTF-8, one complete JSON object, no duplicate object keys at any depth, and no unknown struct fields. Nesting is capped at 64 levels. The owning handler maps decoder failures to its API error contract; domain and engine validation remains separate. The owning public transport applies the request validation before invoking the typed operation.

The public Router owns the OpenAPI 3.1 contract under `openspec/openapi/router.yaml` and its Go adapter. Product configuration is exposed through the authenticated Configuration RPC. Contract changes must update the owning schemas, adapter validation and acceptance scenarios together.

#### State and consistency

Mutable engine state is persisted as engine-owned JSON documents in Core's scoped `data.records`; durable workflow state is stored separately in `coordination`. File bytes are immutable Core files. Cross-system operations (database records plus file operations) are sagas: persist idempotency/progress, make each Core operation repeatable, verify all outputs, and expose `ready` only after cleanup/finalization succeeds. No engine can claim a distributed transaction across Core files and engine records.

Создание дочернего Website page snapshot — структурная операция Website в том же `page_id`. Она не запускает Content operation и не копирует, не сбрасывает и не блокирует selections. Selections остаются привязаны к стабильным ID страницы и placement/input; совпавшие ID действуют в child, отсутствующие остаются сохранёнными как inactive orphans. Новый placement не получает выбор до отдельного редактирования Content. Ни один engine не вызывает другой. Fork не меняет Router routes, системную модель или публикацию. Content не читает и не мигрирует selection records со scope `page_snapshot`; инициализация не удаляет записи. Core Coordinator хранит только generic operation IDs и opaque payload; он не знает Website или Content concepts.

#### Acceptance for this scaffold

- every engine has an independently buildable Go module and aggregate typed presentation contract;
- each engine declares only its own module-data namespaces and non-empty operation inventory;
- every feature has the `model`, `application`, `repository`, and `pkg` package boundaries;
- Router HTTP and Configuration RPC are independently scoped presentation adapters;
- only Core contains Atlas migrations or storage clients; engines and HTTP packages cannot import Core internals;
- minimal and full composition profiles compile, and omitted engines are not advertised as available;
- tests cover contract registration, authorization boundaries, idempotency and HTTP error behavior once adapters are implemented.

This scaffold does not claim that the Websites import/build worker, Router matching/delivery algorithms, Content/Forms use cases, or the full admin interface are complete. Those remain domain implementation work under their own acceptance criteria.

## Requirements

### Requirement: Engine and Presentation API contracts

Система MUST обеспечивать следующее поведение: Ingress не выполняет произвольную bus-операцию. Полный контракт и ограничения приведены в разделе «Детальные требования».

#### Scenario: Проверка контракта

- **WHEN** Клиент передаёт неизвестный идентификатор операции через HTTP
- **THEN** Ingress не выполняет произвольную bus-операцию
