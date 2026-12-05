# Worker operational acceptance r245 — Media cancellation, retry and cleanup

## Run scope

- Run ID: `r245-media-recovery-20261205`, branch `readiness-20261123`, source commit `07599afd3260dd80ad266d913daa3d38ca2cd564` plus the current acceptance-test and runner changes.
- The run used only the new disposable Compose project `website-qa-r245-media-recovery-20261205`, its two PostgreSQL/MinIO containers, run-owned tmpfs data, network, bucket and ports. Exact database names, paths, images and resource identifiers are in the [preflight manifest](../../output/e2e/r245-media-recovery-20261205/preflight-manifest.txt).
- Before startup, all run paths, project containers/network/volumes and ports were absent. The six pre-existing `wengine-local-20261205-8b2f6c-*` observability containers were recorded by ID and preserved.
- PostgreSQL and S3 credentials were generated in the run-private 0600 environment file. Media and Prerender images were digest-pinned.

## WORKER-MEDIA-002 — cancellation, reconstruction and idempotent replay

- A versioned Media `OperationTask` with a stable task ID, emission key and canonical profile was cancelled while its worker handler was inside processing. The handler returned `context.Canceled`; the durable run record remained available in Core, and the task had no output or FileSet change.
- A newly constructed `V2Handler` using the same Core store retried the exact task payload and emission key. It returned a verified immutable Core file. A second reconstructed handler replayed the same file ID, checksum and size without creating another output. The FileSet contained exactly the source and that one output; source metadata and staging were unchanged/empty.

## WORKER-MEDIA-003 — success, failure and cancellation cleanup

- A real pinned FFmpeg sandbox processed a valid source. Core returned a committed immutable output whose checksum and byte size matched the worker result; temporary staging was empty after completion.
- A real 80×80 source exceeded the configured 4096-pixel cap. FFmpeg refused it after the sandbox staged the input; the worker returned the expected error, removed the staging directory and created no derivative or FileSet membership.
- A separate worker task was cancelled at its processing gate. It returned `context.Canceled`, produced no derivative, and left both the FileSet and the prior committed output unchanged. The staging root was empty.

## Commands and result

- Acceptance runner unit tests: `python3 tests/qa/test_website_acceptance_runner.py` — 2/2 passed; [log](../../output/e2e/r245-media-recovery-20261205/acceptance-runner-tests.log).
- Central test overlay compile: `python3 tests/go-overlay.py > /Users/docup/Projects/.website-engine-qa-r153-uipol/r245-media-recovery-20261205/overlay.json`, then `GOCACHE=/Users/docup/Projects/.website-engine-qa-r153-uipol/r245-media-recovery-20261205/go-build go -C main test -overlay=/Users/docup/Projects/.website-engine-qa-r153-uipol/r245-media-recovery-20261205/overlay.json -tags=website_acceptance ./cmd/zubrium -run '^$'` — passed, compile only (0 tests intentionally run).
- Full disposable Website integration: `tests/qa/run-website-red.sh integration` — exit 0. All six registered fixtures passed, and the runner now requires exact `WORKER-MEDIA-001`, `WORKER-MEDIA-002` and `WORKER-MEDIA-003` PASS lines under `TestWebsiteMediaDerivativeAcceptance/WEB-019`.
- [Integration log](../../output/e2e/r245-media-recovery-20261205/website-red-integration.log), [stack setup log](../../output/e2e/r245-media-recovery-20261205/stack-up.log), [preflight manifest](../../output/e2e/r245-media-recovery-20261205/preflight-manifest.txt).

## Cleanup

`tests/qa/docker/down.sh r245-media-recovery-20261205` completed with Docker context `colima-codex-r153-uipol` and the run-scoped private `TMPDIR`. Post-cleanup inspection confirmed the exact two project containers, project network, host listeners on 55483/59164/59165, env/config/wrapper and Go cache/overlay root are absent; no named volumes were created. The six pre-existing observability containers retained their original IDs. [Pre-cleanup inventory](../../output/e2e/r245-media-recovery-20261205/pre-cleanup-inventory.txt), [cleanup verification](../../output/e2e/r245-media-recovery-20261205/cleanup-verification.txt).
