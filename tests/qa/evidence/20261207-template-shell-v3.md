# Page-template shell v3 acceptance — 7 December 2026

## Scope and isolation

- Checkout: `dev_v2`, `HEAD 5493dc9`, current working tree, run ID
  `template-shell-v3-r01-20261207`.
- Browser UI source: this checkout's Admin Vite server at
  `http://127.0.0.1:53279/admin/site/templates` (loopback only).
- Disposable resources: Vite PID `17847`, loopback port `53279`, Playwright
  session `template-shell-v3-r01` (browser PID `17889`), and temporary files
  under `output/playwright/page-template-shell-v3-r01-20261207/`.
- The browser intercepted Admin API routes and used in-memory fixtures. A
  specific `/api/files` fixture served one ready `text/css` file. No product
  backend, PostgreSQL/SQLite database, object store, container, volume or user
  data was used. UI write responses below are fixture responses, not durable
  integration results.
- No publication request was sent. The template-shell action issued only the
  configured global-shell draft `PUT`; its success toast stated that publication
  had not started.

## Independent input/result scenarios

Denominator: **5 backend/application/HTTP scenarios + 1 browser UI scenario =
6/6 PASS for this template-shell follow-up**. The browser result is UI/client
contract evidence only; it does not prove live HTTP/PostgreSQL integration.

| ID | Input | Expected result | Actual result |
| --- | --- | --- | --- |
| TEMPLATE-SHELL-001 | Validate a v3 template with a complete shell; change only one head entry and recompute the digest. | Shell is retained and included in template identity. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-001`; focused Website acceptance command passed. |
| TEMPLATE-SHELL-002 | Explicitly migrate stored v1 and v2 templates using a pinned current shell draft. | Revision/digest advance; page configuration and custom-field state are preserved; legacy reads do not migrate. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-002`. |
| TEMPLATE-SHELL-003 | Submit stale template revision, shell revision and shell digest independently; race a competing Core record update against migration, then retry with the refreshed template revision. | Each stale/racing write conflicts without overwriting the competitor; explicit retry migrates the latest legacy revision. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-003`; Core CAS race preserved the competitor's revision/name, then the pinned retry added the shell and advanced exactly one revision. |
| TEMPLATE-SHELL-004 | Materialize/apply a page template while global shell state differs. | Page work uses page structure only; global shell revision/digest do not change. | PASS: `TestPageTemplateShellAcceptance/TEMPLATE-SHELL-004`. |
| TEMPLATE-SHELL-005 | Omit required expected shell revision when it is zero, then submit explicit zero with exact pins. | Omission is 400 without an application call; explicit zero reaches Website and returns the migrated revision/ETag. | PASS: `TestPageTemplateShellMigrationHTTPAcceptance/TEMPLATE-SHELL-005`; focused HTTP test passed. |
| UI-TEMPLATE-SHELL-001 | In the isolated browser, open a legacy template, preview and confirm migration; edit a v3 template shell; select a CSS asset, cancel the picker, discard the unsaved template edit; preview a separate promotion to the site draft. | Legacy becomes current; shell builder/media selection work; cancelling the picker preserves the prior selection; unsaved edits require confirmation; promotion saves only the site draft and does not publish. | PASS: browser showed legacy revision `1 → 2`; migration request carried `If-Match: "1"`, expected shell revision `0` and exact digest; CSS `template-theme.css` was selectable and the same selection remained after picker cancellation; template discard showed the unsaved-changes alert; shell promotion sent `PUT /api/admin/site/document-shell` with `If-Match: "0"` and the UI reported draft saved/publication not started. No publication endpoint was called. |

## Browser layout and accessibility observations

- At `390×844` in dark mode, the template editor dialog measured `358px`; after
  fixing nested grid min-width constraints, form and active panel measured
  `316px`, `scrollWidth` equaled `clientWidth`, and document width remained
  `390px`. The fixed mobile editor is shown in
  [the mobile screenshot](20261207-template-shell-v3-mobile.png).
- Before the fix, the form/panel expanded to `403px` and controls were clipped.
  The root cause was intrinsic minimum sizing of the dialog form and nested
  document-editor grid children. The form, structure section and inspector now
  have `min-w-0` at those grid boundaries.
- At `1280×900` in light mode, dialog width was `1152px`, form/panel width
  `1110px`, with no horizontal document overflow; see
  [the desktop screenshot](20261207-template-shell-v3-desktop.png).
- Keyboard `ArrowRight` moved the selected tab from «Оболочка» to «Поля». Tab
  navigation reached the Meta action with the configured visible focus ring.
- After a fresh reload, closing an unchanged template (including after switching
  tabs) did not prompt. After adding a CSS asset, closing asked for confirmation;
  discarding closed the editor without sending a template write.
- Browser console reported **0 errors**. Three early `/api/files` requests
  returned fixture `500` before the mock supplied that endpoint; after adding
  the isolated file fixture, picker requests returned `200` and CSS selection
  completed. This was a browser fixture gap, not a live-service failure.

## Commands and outcomes

- From `engines/website`: `go test ./...`, `go vet ./...`, `go build ./...` —
  PASS; focused acceptance with the repository overlay passed for
  `TestPageTemplateShellAcceptance` and exact template materialization.
- From `presentation/admin/sites`: `go test ./...`, `go vet ./...`,
  `go build ./...` — PASS; focused overlaid migration HTTP acceptance — PASS.
- From `pkg`: `go test ./...`, `go vet ./...`, `go build ./...` — PASS.
- From `main`: default and `-tags=full` `go test ./...`, `go vet ./...`,
  `go build ./...` — **6/6 PASS**; static Admin operation allowlist and overlaid
  OpenAPI structure/operation/DTO selectors — PASS.
- From `workers/prerender`: `go test ./...`, `go vet ./...`, `go build ./...` —
  **3/3 PASS**; `go test` reports `[no test files]` in the worker module package.
- Separate worker acceptance overlay mapped all seven files from
  `tests/go/workers/prerender/`: **26/27 top-level tests PASS, 1/27 SKIP**;
  exact shell tree/verified CSS test and overlay `go vet` passed. The skipped
  Docker lifecycle test requires a digest-pinned disposable image/executor.
- Combined relevant Go module checks: **18/18 commands PASS** (Website, pkg,
  Admin sites, prerender worker and main default/full profiles).
- From `frontend/`: Admin typecheck, test, build and `pnpm lint` — **4/4 PASS**;
  Vitest **342/342 tests in 73/73 files**. Build emitted the Admin bundle into
  `pkg/static/dist/` as designed.
- The first direct ESLint invocation from `frontend/` used the config with the
  wrong relative root and failed. The prescribed `pnpm lint` script changes to
  repository root and passed; no source or lint dependency changes were needed.

The focused template-shell result does not close the separate global-shell
PostgreSQL/S3 publication fan-out and stale-activation acceptance gate recorded
in the active TODO. At the latest host check on 7 December 2026, `df -h .`
reported `13 GiB` available, below the recorded `14 GiB` disposable Compose
prerequisite. The system as a whole is not declared release-ready.

## Cleanup verification

- Closed Playwright session `template-shell-v3-r01` and stopped Vite PID `17847`.
- Confirmed no process listens on ports `53279` or `53280`; Playwright reports
  `(no browsers)`.
- Removed only the run-created temporary directory
  `output/playwright/page-template-shell-v3-r01-20261207/` after copying the two
  reviewed screenshots into this evidence directory. Verified both PNGs remain.
- No containers, databases, object stores, buckets, volumes or other persistent
  resources were created.
