# Worker operational acceptance r244 — preflight

## Scope and isolated resources

- Run ID: `r244-workerops-20261205`.
- Docker context: `colima-codex-r153-uipol`, endpoint `unix:///Users/docup/.colima/codex-r153-uipol/docker.sock`.
- Compose project: `website-qa-r244-workerops-20261205`.
- Containers to be created: `website-qa-r244-workerops-20261205-postgres-1` and `website-qa-r244-workerops-20261205-minio-1`.
- Network to be created: `website-qa-r244-workerops-20261205_default`.
- Named volumes: none. PostgreSQL data and MinIO `/data` use container-local `tmpfs` as declared by `tests/qa/docker/compose.yaml`.
- Host ports: PostgreSQL `55482`, MinIO API `59162`, MinIO console `59163`.
- S3 bucket: `zubrium-core-qa-r244-workerops-20261205`, created inside the new MinIO container only.
- PostgreSQL databases in the new container: `zubrium_core_qa_platform`, `zubrium_core_qa_core`, `zubrium_core_qa_bootstrap`, `zubrium_core_qa_manager_race`, `zubrium_core_qa_credential_race`, `zubrium_core_qa_groups`, `zubrium_core_qa_schema`, `zubrium_core_qa_dirty`, `zubrium_core_qa_engine_data`, `zubrium_core_qa_runtime_role`, `zubrium_core_qa_cache_invalidation_reconnect`, `zubrium_core_qa_coordinator`, `zubrium_core_qa_class_claim`, `zubrium_core_qa_isolated_pools`, `zubrium_core_qa_coordinator_workflow`, `zubrium_core_qa_workflow_race`, `zubrium_core_qa_children`, `zubrium_core_qa_cancel`, `zubrium_core_qa_stale_capability`, `zubrium_core_qa_retry`, `zubrium_core_qa_join`, `zubrium_core_qa_delayed`, `zubrium_core_qa_restart`, `zubrium_core_qa_restart_pending`, `zubrium_core_qa_takeover`, `zubrium_core_qa_retention`, `zubrium_core_qa_dependency`, `zubrium_core_qa_dependency_wait`, `zubrium_core_qa_exhausted`, `zubrium_core_qa_coordinator_lifecycle`, and `zubrium_core_qa_owner_result_r244-workerops-20261205`.
- Run-only paths: private env `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-r244-workerops-20261205.env`; Docker config `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-docker-config-r244-workerops-20261205`; Atlas wrapper `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-atlas-wrapper-r244-workerops-20261205.py`; Go overlay/cache root `/Users/docup/Projects/.website-engine-qa-r153-uipol/r244-workerops-20261205/`; test-created staging directories remain under that root; run output `/Users/docup/Projects/website engine/output/e2e/r244-workerops-20261205/`.
- Teardown is limited to `tests/qa/docker/down.sh r244-workerops-20261205`, followed by independent checks for these exact containers, network, volumes, listeners and paths. No existing database, bucket or volume is in scope.

## Preflight evidence

- Checkout HEAD before this acceptance change: `f17aa42a50d474e112ff4e1d810752bec808a135`; branch `readiness-20261123`; existing user-owned untracked `.claude/` and `.idea/LanguageServersSettings.xml` are preserved.
- The run-specific project, network, volume, env/config/wrapper paths and output directory did not exist before the run.
- Ports `55482`, `59162`, `59163` had no listeners. Host disk had 15 GiB free.
- Docker context `colima-codex-r153-uipol` was already running. Local pinned images were present: Media `jrottenberg/ffmpeg@sha256:8ec1ee1f6a0fcd37c97725827b6b7832795c9596e3439b8da56d7700d61ae778`; Prerender `website-qa-codex-r153-uipol-prerender@sha256:d488f05a91add90dd176784ac7eaeae05e853cab258d85ad4297f3840c8b0ea1`.
- Six pre-existing `wengine-local-20261205-8b2f6c-*` observability containers and their network/volumes are outside this run and will be checked after teardown.

## Execution and result

- The run-scoped Docker context was verified as `colima-codex-r153-uipol`; the only project containers were `website-qa-r244-workerops-20261205-postgres-1` and `website-qa-r244-workerops-20261205-minio-1`, both healthy. The full host still had about 14.5 GiB free before Media acceptance. No pre-existing `wengine-local-20261205-8b2f6c-*` resources were in the project.
- `WORKER-ARCHIVE-001/002/003` passed in two fresh focused invocations. They covered exact archive bounds and one-over rejection; cancellation and same-task recovery; success, malformed ZIP failure, cancellation during a blocked read, staging cleanup, source deletion after commit, and byte-identical retained committed outputs. Full command and result details: [r244 worker evidence](20261205-r244-worker-bounds.md). Logs: [first](../../output/e2e/r244-workerops-20261205/archive-cleanup-recovery.log), [repeat](../../output/e2e/r244-workerops-20261205/archive-cleanup-recovery-repeat.log).
- `WORKER-MEDIA-001` passed on the same disposable run. The real pinned FFmpeg sandbox applied explicit pixels, streams and frame bounds, rejected over-pixel, over-stream and output-size inputs without publishing files, rejected a ten-frame source at `max_frames=2` without truncating it, accepted an exact two-frame source, and ran three independent jobs at concurrency two. Staging, source and FileSet assertions passed. See the [Media log](../../output/e2e/r244-workerops-20261205/media-resource-bounds-final.log) and [full evidence](20261205-r244-worker-bounds.md).
- The full registered integration rerun passed after the final Media frame-rejection implementation: `tests/qa/run-website-red.sh integration` exited 0 with all six fixtures and their declared nested WEB IDs passing. The log is [here](../../output/e2e/r244-workerops-20261205/website-red-integration-final.log). Teardown used only `tests/qa/docker/down.sh r244-workerops-20261205` with the verified context. [Pre-cleanup inventory](../../output/e2e/r244-workerops-20261205/pre-cleanup-inventory.txt) and [post-cleanup verification](../../output/e2e/r244-workerops-20261205/cleanup-verification.txt) confirm removal of the exact containers, network, host listeners, private env/config/wrapper and Go cache/overlay; no named volumes existed. All six pre-existing observability container IDs remained unchanged.
