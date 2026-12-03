# Domain-independent routing Implementation Plan

> **For agentic workers:** Use the executing-plans skill and verify each task against its stated contract before marking it complete.

**Goal:** Make route identity and delivery independent of domains and put public domain/CORS policy at the external proxy, with a matching Admin UI and specifications.

**Architecture:** Router stores and resolves a single system-wide route set by canonical path and match type. The external proxy owns incoming domain and public CORS policy. Admin retains exact Origin and CSRF validation for cookie sessions. Existing routes are removed only by an explicit controlled cleanup and recreated; ordinary startup never deletes route data.

**Tech Stack:** Go modules, Core scoped record capability, process-local bus, OpenAPI 3.1, React/TypeScript, PostgreSQL/MinIO acceptance resources.

**Spec:** `spec/engines/router/SPEC-router-engine.md`, `spec/presentation/openapi/router.yaml`, affected Website and Forms contracts.

## Global Constraints

- Preserve existing checkout changes and unknown databases, buckets, volumes and user data. Use only explicitly identified disposable resources for destructive QA.
- One public Router listener; no host-scoped route identity, selection, cache key, request fingerprint, or Admin filter.
- No compatibility aliases, hidden defaults, automatic deletion of user routes, or Core ownership violations.
- Preserve exact/prefix matching, revision/CAS, idempotency, access checks and public upload boundaries.
- Do not migrate old host-scoped routes; the user chose explicit cleanup and recreation. Keep exact Origin and CSRF validation for Admin.

## Review Focus

- Old host-scoped routes, including duplicate paths, must never be merged or discarded silently during startup.
- Host/Forwarded header variations must not change route, cache, upload idempotency or publication target.
- A path collision involving exact and prefix routes must obey a single documented rule.
- Cookie, CSRF and Origin controls must enforce the agreed trust boundary for state-changing and streaming Admin requests.
- Website form bindings, published route references, pending workflows and restart must not retain an implicit host dependency.

### Task 1: Establish route data and security contracts

**Files:** `spec/engines/router/SPEC-router-engine.md`, affected Website/Forms specs, `spec/presentation/openapi/router.yaml`, `tests/ACCEPTANCE-MATRIX.md`.

- [x] Record the user's decisions on legacy path collisions and Admin session protection.
- [x] Specify route identity, collision behavior, proxy contract, API removal, existing durable state handling and executable input/result scenarios with denominators.
- [x] Check every affected interface and user-visible workflow against the new contracts.

### Task 2: Change Router data and application contracts

**Files:** `pkg/contracts/router*.go`, `engines/router/features/routes/`, `engines/router/presentation/`, Router tests.

- [x] Verify host-independent identity, path matching, concurrent creates, CAS and the agreed old-data behavior with regression and disposable PostgreSQL acceptance.
- [x] Remove host from active models, route indexes/keys, use cases and bus contracts; retain only legacy-index decoding required by the explicit whole-set cleanup. The production route cleanup itself is path-only and never runs at startup.
- [x] Run Router module checks and targeted disposable PostgreSQL acceptance; ordinary startup preserved seeded legacy records, while explicit preview/confirm cleanup removed only the disposable route set and receipts.

### Task 3: Change ingress and dependent workflows

**Files:** `presentation/router/`, `main/internal/composition/`, publication, Forms and Website bindings, corresponding contracts and tests.

- [x] Verify Host and forwarded headers do not select routes, change upload identity or alter the path-only cache namespace.
- [x] Remove host from routing, route cache, upload fingerprint, publication and route-derived feature bindings. Admin exact Origin/CSRF remains; public CORS belongs to the proxy.
- [x] Verify cleanup authorization, CSRF, locale, upload, route publication and configured listener behavior with isolated E2E scenarios.

### Task 4: Change Admin and validate

**Files:** `frontend/admin/src/api.ts`, `types.ts`, Router/Forms/Website pages, frontend and browser tests.

- [x] Test route creation/listing and Forms publication by path without entering a host; exercise cancellation, keyboard activation and mobile layout in browser E2E.
- [x] Remove host fields, filters, absolute route bindings and misleading copy; align schemas and requests with OpenAPI.
- [x] Run affected Router module tests/vet/build, Admin checks, and full browser/E2E scenarios against this checkout on identified disposable resources.
- [x] Update QA report and acceptance matrix with commands, results and limitations. The full checkout remains dirty with unrelated Website Engine work; only this domain-routing slice is verified here.
