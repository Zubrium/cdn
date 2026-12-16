# Page feature tree verification

Base checkout before this verification wave: `0d096b0`. Results cover the
working changes committed with this evidence. Existing unrelated user changes
were excluded. The independent acceptance denominator is 12, with 6 complete
unit scenarios and 6 requiring additional evidence.

## Local checks

- From each of `pkg`, `engines/website`, `workers/archive`,
  `workers/prerender`, `presentation/admin/sites`: `go test -p 1 ./...`,
  `go vet -p 1 ./...`, `go build -p 1 ./...` passed, 15/15 commands.
- From `main`: `go test -p 1 ./internal/publication` passed. The attempted
  `go test -p 1 -tags full ./internal/composition -run '^TestRequirePublishedDocumentShellPin$'`
  failed during dependency download with an unexpected EOF from
  proxy.golang.org. Full-profile checks remain pending.
- From `frontend`: Admin typecheck, test (327/327), build and `pnpm lint`
  passed. Build output was directed to a new temporary directory and removed.
- `node --check tests/qa/run-feature-tree-browser.mjs` passed.

## Browser fixtures

`tests/qa/run-feature-tree-browser.mjs` used Playwright 1.64.1, installed
Google Chrome and Lighthouse 12.8.2. It served two pages on an ephemeral
127.0.0.1 port, checked static content, shared button library, client-only
panel hydration, absence of lifecycle failures and keyboard focus. Both Lighthouse runs
completed without runtime errors.

| Page | Performance | Accessibility | Best practices | SEO |
| --- | ---: | ---: | ---: | ---: |
| /page/one | 1.00 | 1.00 | 0.89 | 1.00 |
| /page/two | 1.00 | 1.00 | 0.89 | 1.00 |

This is a browser fixture using the real feature host and fixture modules.
It does not exercise the production Docker sandbox, Core storage, ZIP import,
live Admin API, Coordinator or Router CAS. No database, bucket or Docker
resource was created. The run-specific directory
`/tmp/website-tree-qa-jmVpBSfB` was removed and its absence verified.
The browser script removes its own generated report directory in a finally block.

`TestFixturePagesPinSharedButtonLibrary` additionally creates a template and two
inherited pages using the five fixture manifests and verifies the pinned button
library in both saved snapshots. Its Core store is in memory. It does not import ZIPs.

GitHub Actions run 49849489209 passed the browser job and focused Go checks.
The full composition step failed on a stale test referencing the removed template
adapter. The test was updated to check snapshot CAS fields in the next commit.

The [hosted workflow](../../../.github/workflows/feature-tree-qa.yml) repeats
the focused Go and Admin checks and browser fixture. Its result is recorded
separately by GitHub Actions.

## Follow-up verification

Run 49850298178 passed the browser job and focused Go checks, then failed on
old expected operation counts and missing Admin build assets in the workflow.
Run 49850298329 also exposed a 50 ms PostgreSQL TTL test that expired under
coverage load. The operation counts and workflow order were corrected, and the
test now allows one second for its pre-expiry read. Website allocates new
placement IDs on save, preserving saved and inherited IDs.
