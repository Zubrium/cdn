# Prerender operational acceptance r248

## Isolated run

- Run ID: `r248-prerender-ops-20261205`, checkout branch `readiness-20261123`, source HEAD `59635357e284b74014c43fd49ad731565ea9b51c` plus the current acceptance-test changes.
- Docker context: `colima-codex-r153-uipol`; integration used only the new project `website-qa-r248-prerender-ops-20261205`, its PostgreSQL and MinIO containers, network, tmpfs databases, and bucket `zubrium-core-qa-r248-prerender-ops-20261205`.
- Ports: PostgreSQL `55486`, MinIO API `59170`, MinIO console `59171`. No named volumes. Exact database names, image digests, paths, container/network IDs and pre-cleanup inventory: [preflight manifest](../../../output/e2e/r248-prerender-ops-20261205/preflight-manifest.txt), [pre-cleanup inventory](../../../output/e2e/r248-prerender-ops-20261205/pre-cleanup-inventory.txt).
- Before startup, this project's paths/resources were absent and the three ports were free. Six pre-existing observability containers were inventoried and excluded from cleanup.

## Operational scenarios

- `WORKER-PRERENDER-001` — rendered the real pinned `static-lifecycle` feature plan with CPU `1`, memory `536870912` bytes, `128` PIDs, 90-second limit, no network and the configured document/artifact caps. The test verified the in-container isolation proof, immutable Core manifest and hydratable route-specific HTML.
- `WORKER-PRERENDER-002` — reconstructed the worker and replayed the same durable Coordinator child identity/emission key; the immutable manifest ID and input digest remained unchanged. The enclosing WEB-032 also exercised service replay, bounded retry, cancellation/timeout and a stale Router CAS; the prior/competing artifact remained active after stale activation was rejected.
- `WORKER-PRERENDER-003` — performed a separate successful render, verified the immutable document checksum, then rejected a corrupted pinned asset before writes, cancelled a pending feature render and hit a caller deadline. Each failed attempt wrote no artifact, removed its container/staging, and left the successful document bytes, checksum and size unchanged.

## Commands and result

- `tests/qa/run-website-red.sh integration` — **exit 0** on the fresh r248 disposable PostgreSQL/S3 stack. All six registered Website integration fixtures passed. The runner required the exact PASS lines for all three Prerender IDs; output: [integration log](../../../output/e2e/r248-prerender-ops-20261205/website-red-integration.log).
- `python3 tests/qa/test_website_acceptance_runner.py` — 2/2 passed.
- `go -C main test -count=1 -tags=website_acceptance -overlay=/tmp/website-engine-r247-overlay.json -run '^$' ./cmd/zubrium` — compile-only acceptance package check passed after the final test changes.
- `git diff --check` — passed.

## Cleanup

- `DOCKER_CONTEXT=colima-codex-r153-uipol tests/qa/docker/down.sh r248-prerender-ops-20261205` — exit 0.
- Independent cleanup verification found no r248 containers, network, volumes, listeners, credentials, Docker config, Atlas wrapper, private TMPDIR or Go cache. The six pre-existing observability container IDs were unchanged. See [cleanup log](../../../output/e2e/r248-prerender-ops-20261205/cleanup.log) and [verification](../../../output/e2e/r248-prerender-ops-20261205/cleanup-verification.txt).

The scenario IDs are operational worker checks, not a Compose deployment proof. The separate full-profile Compose executor startup blocker remains tracked in the active TODO and QA report.
