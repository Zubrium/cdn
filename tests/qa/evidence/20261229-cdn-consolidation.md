# CDN consolidation checks

The candidate combines dev_v2 OpenSpec migration with readiness-core-v3-qa-20261229
at 49b61fc. Core is pinned to 3a18190352cb as a development pseudo-version.
The merged tree has additional QA changes, so earlier branch results do not
establish acceptance of this tree.

| Check | Result |
| --- | --- |
| `npx --yes @fission-ai/openspec@2.5.0 validate --all --strict --no-interactive` | 27/27 items passed |
| `python3 -m unittest discover -s tests/qa -p 'test_*.py'` | 91/91 passed |
| Focused `go test` with generated overlay in engines/website | 2/2 named scenarios passed, TEMPLATE-SHELL-001 and TEMPLATE-SHELL-004 |
| Focused `go test` for DockerWorker in workers/prerender | Skipped locally, requires run-scoped Docker/mTLS |

The obsolete template-shell migration scenarios 002, 003 and 005 were removed
from the active ledger because clean initialization removed their migration
API and implementation. Current snapshot and page-application behavior is
covered by 001 and 004.

## Hosted checks

| Revision | Result |
| --- | --- |
| `569d70d` | [OpenSpec](https://github.com/Zubrium/cdn/actions/runs/52579348606), [Go](https://github.com/Zubrium/cdn/actions/runs/52579348549), [Compose](https://github.com/Zubrium/cdn/actions/runs/52579348777), [persistence](https://github.com/Zubrium/cdn/actions/runs/52579348849) passed |
| `569d70d` | [Browser](https://github.com/Zubrium/cdn/actions/runs/52579348543) failed at UI-POL-006 because the autosave could race the assertion |
| `612a903` | [Browser](https://github.com/Zubrium/cdn/actions/runs/52582370827) and [Go](https://github.com/Zubrium/cdn/actions/runs/52582370818) passed after the test-only fix |

Compose includes the run-scoped Docker/mTLS prerender worker test. The browser
fix changes only the test; prior Compose and persistence results apply to the
unchanged production code. These checks do not certify a stable Core release.
