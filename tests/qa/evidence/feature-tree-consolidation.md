# Feature tree and Shop consolidation

The checks below were run in the temporary merge checkout before publishing.
The hosted sandbox is a separate acceptance gate.

| Check | Result |
| --- | --- |
| Go workspace modules, test/vet/build | 23/23 modules, 69/69 commands passed, with and without test overlay |
| Website, Shop and Prerender race tests | 3/3 passed with test overlay |
| Main full profile, test/vet/build, after Admin build | passed |
| Admin typecheck, test, build and workspace ESLint | passed, 332/332 tests |
| Website tagged acceptance, uncached | passed; 34/49 ledger scenarios observed as passing |
| Prerender fixture plan validation | passed |
| Full Website integration test compilation | passed |
| OpenSpec 2.5.0 strict validation | 29/29 passed |

Commands used include `python3 tests/go-overlay.py` followed by
`go test -count=1 -tags website_acceptance -overlay=<generated> ./...` in
`engines/website`. The overlay adds the centralized Go test suites.
The ledger was matched against the JSON test events. Integration-only
scenarios and the hosted browser/sandbox gate remain blocked locally.
A passing compilation does not establish integration acceptance.

## Hosted acceptance

Source commit `2c534b5`. The [disposable sandbox run](https://github.com/Zubrium/cdn/actions/runs/53168189635)
passed. Its downloadable artifact contains the preflight manifest, command logs,
per-route SQL outcomes, browser results and cleanup verification.

| Input | Expected result | Actual result |
| --- | --- | --- |
| Full Compose profile, one Router listener | Ready, path-only routing | PASS 1/1; health and readiness 204 |
| Real document, layout, article and shared button ZIPs | Two inherited pages render and hydrate | PASS 2/2 |
| Client-only feature on second page | Browser mounts the client subtree | PASS 1/1 |
| Incompatible library and throwing feature | Reject import use; preserve active route on failed build | PASS 1/1 each |
| Admin preview, competing edit and unsaved navigation | Independent child updates and conflict guard | PASS 2/2 pages, 1/1 conflict |
| One valid and one missing publication snapshot | Successful and failed targets recorded in the same durable run | PASS 1/1 |
| Real mTLS Prerender worker, replay and cancellation | Stable artifact and no write after deadline | PASS 1/1 |
| Lighthouse on the two sandbox artifacts | Scores collected for both routes | 2/2; performance 1.00, accessibility 1.00, best practices 0.93, SEO 0.90 each |
| Run-owned resources | No remaining containers, network, volumes, images, staging, context or listeners | PASS 1/1 |

[Feature tree verification](https://github.com/Zubrium/cdn/actions/runs/53168189626)
passed. [Core and modular build](https://github.com/Zubrium/cdn/actions/runs/53168189741)
passed, including `make vet`, `make test`, `make test-full`, coverage,
builds and dev-fixtures tests. The full browser ledger and WEB-038 were not run by this
sandbox. The 34/49 tagged Website result above is a separate local scope.

## Forms cleanup test stability

The final coverage run on `a3928b3` exposed a race in the test's observation of
the buffered cleanup error. The test now waits for both the reported error and
the completed cleanup. The implementation is unchanged.

| Check | Result |
| --- | --- |
| Forms cleanup test, `-count=100 -cover` | 100/100 passed |
| Forms cleanup test, `-race -count=30` | 30/30 passed |
