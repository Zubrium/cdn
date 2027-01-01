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
