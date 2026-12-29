# CDN consolidation checks

The candidate combines dev_v2 OpenSpec migration with readiness-core-v3-qa-20261229
at 49b61fc. Core is pinned to 3a18190352cb as a development pseudo-version.
The merged tree has additional QA changes, so earlier branch results do not
establish acceptance of this tree.

| Check | Result |
| --- | --- |
| `npx --yes @fission-ai/openspec@2.5.0 validate --all --strict --no-interactive` | 27/27 items passed |
| `python3 -m unittest discover -s tests/qa -p 'test_*.py'` | 91/91 passed |
| `go test -overlay=<generated overlay> -count=1 -v -run '^(TestPageTemplateShellSnapshot|TestPageTemplatesCRUDAndApplyMaterializesExactRevision)$/^(TEMPLATE-SHELL-001|TEMPLATE-SHELL-004)$' ./application` in engines/website | 2/2 named scenarios passed |
| `go test -overlay=<generated overlay> -count=1 -run '^TestDockerWorkerPublishesPinnedLifecycleArtifact$' -v .` in workers/prerender | Skipped locally, requires run-scoped Docker/mTLS |

The obsolete template-shell migration scenarios 002, 003 and 005 were removed
from the active ledger because clean initialization removed their migration
API and implementation. Current snapshot and page-application behavior is
covered by 001 and 004. Full Compose, browser and persistence checks must run
against the merged commit.
