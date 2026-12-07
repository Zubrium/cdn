# Page templates v2: typed fields and explicit multi-page apply

Checkout: `dev_v2`, HEAD `cc3e10e` plus the current working tree. This run covers
the page-template additions made in this checkout; earlier user changes were
preserved. Browser/API behavior used only the current Admin Vite server on
`127.0.0.1:5187`. Its proxy target was the closed loopback address
`127.0.0.1:1`; Playwright intercepted all `/api/admin/*` calls and supplied
in-memory fixtures. No database, bucket, volume, Docker service, product API,
or user data was used.

## Independent template scenarios

| ID | Input | Expected result | Actual result |
| --- | --- | --- | --- |
| TEMPLATE-FIELDS-001 | Define text, textarea, number, boolean, select, and URL fields; include numeric `0` and boolean `false`; try missing required values, wrong types, duplicate select values, unknown options, and an unsafe URL scheme. | Valid typed values survive; invalid schema/value pairs are rejected before writes. | PASS: `TestPageCustomFieldsAcceptance/WEB-043`, the complete Admin suite, and the browser editor flow. Backend rejects invalid input; the browser/editor keeps zero and false visible. |
| TEMPLATE-COPY-001 | Create a blank template with a required text value; save another template from a ready source page containing a boolean value `false`; create/apply a page from a template and then change the template. | Both creation paths preserve schema and values. Each page receives a copy under its own page ID; later template changes do not mutate the existing snapshot. | PASS: browser captured both template POST bodies; `TestPageTemplatesCRUDAndApplyMaterializesExactRevision/WEB-044` verifies exact-revision create, all six field types, materialization, false/zero, child apply, and parent/page immutability. |
| TEMPLATE-BULK-001 | Select three active pages with ready latest snapshots, inspect the per-page before/after preview, then confirm. Mock A and C as successful and B as a CAS revision conflict. | No apply request occurs before confirmation. Each call carries the same exact template ID/revision, its own expected snapshot ID/revision and a unique idempotency key. A failure is reported per page and does not stop later pages. | PASS: browser preview contained all three complete configurations; three requests used template revision `1`, the matching parent snapshot IDs/revisions, and distinct keys. Mock results were A=succeeded, B=409 conflict, C=succeeded; the Admin result list showed all three outcomes. |

The browser run is a UI/client contract check, not a live API integration test.
Apply requests returned mocked `201` responses for A/C and `409` for B; the
OpenAPI contract declares `202` for accepted operations. The test verifies the
client's handling of successful 2xx responses and per-page conflicts; backend
acceptance separately verifies the real application service behavior. One
expected browser console resource error corresponds to the mocked `409`. During
the source-save flow the fixture reused one template ID for two creates, which
produced a duplicate React key warning; this is a fixture defect, not server
evidence. The browser run produced no uncaught application exception.

## Automated checks

| Command | Result |
| --- | --- |
| `TMPDIR=/tmp tests/qa/run-website-red.sh unit` | PASS; scenario ledger and selected Website acceptance tests, **44/44 registered scenarios** with no gaps or blocked entries. Includes `WEB-043` and `WEB-044`. |
| `TMPDIR=/tmp tests/qa/run-website-red.sh contract` | PASS; Website contract scenarios, `TestWebsiteAdminHTTPAcceptanceWEB017`, and the Admin Website contract Vitest selector. |
| `cd main && go test ./cmd/zubrium -count=1 -overlay=<(python3 ../tests/go-overlay.py) -run '^(TestOpenAPIContractsAreVersionedAndStructurallyValid|TestOpenAPIOperationsMatchRegisteredHTTPHandlers|TestOpenAPIOperationIDsAreUniqueAcrossModules|TestWebsiteBuildContractFieldsMatchGoTypes)$'` | PASS; OpenAPI YAML structure, operation registration, unique IDs, and Website Go contract fields match. |
| `go test ./...` from `engines/website/` | PASS. |
| `go vet ./...` from `engines/website/` | PASS. |
| `go build ./...` from `engines/website/` | PASS. |
| `pnpm --filter @website-engine/admin typecheck` from `frontend/` | PASS. |
| `pnpm --filter @website-engine/admin test` from `frontend/` | PASS, **326/326 tests in 71 files**. React server-render `useLayoutEffect` warnings remain in existing SSR tests. |
| `pnpm --filter @website-engine/admin build` from `frontend/` | PASS; production bundle generated. |
| `pnpm lint` from `frontend/` | PASS, full Admin ESLint with `--max-warnings=0`. |

No live database/API integration was run for bulk apply. It remains separately
covered by per-page Website service CAS behavior, while browser automation here
confirms the preview/confirmation/result interaction against a disposable
in-memory API fixture.
