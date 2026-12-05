# Worker operational acceptance r242 — preflight

## Scope and isolated resources

- Run ID: `r242-workerops-20261205`.
- Docker context: `colima-codex-r153-uipol`, endpoint `unix:///Users/docup/.colima/codex-r153-uipol/docker.sock`.
- Compose project: `website-qa-r242-workerops-20261205`.
- Containers to be created: `website-qa-r242-workerops-20261205-postgres-1` and `website-qa-r242-workerops-20261205-minio-1`.
- Network to be created: `website-qa-r242-workerops-20261205_default`.
- Named volumes: none. PostgreSQL `/var/lib/postgresql/data` and MinIO `/data` use container-local `tmpfs` only.
- Host ports: PostgreSQL `55480`, MinIO API `59158`, MinIO console `59159`; all were unbound at preflight.
- S3 bucket: `zubrium-core-qa-r242-workerops-20261205`, created only inside the run's MinIO container.
- PostgreSQL databases in the run's new container: `zubrium_core_qa_platform`, `zubrium_core_qa_core`, `zubrium_core_qa_bootstrap`, `zubrium_core_qa_manager_race`, `zubrium_core_qa_credential_race`, `zubrium_core_qa_groups`, `zubrium_core_qa_schema`, `zubrium_core_qa_dirty`, `zubrium_core_qa_engine_data`, `zubrium_core_qa_runtime_role`, `zubrium_core_qa_cache_invalidation_reconnect`, `zubrium_core_qa_coordinator`, `zubrium_core_qa_class_claim`, `zubrium_core_qa_isolated_pools`, `zubrium_core_qa_coordinator_workflow`, `zubrium_core_qa_workflow_race`, `zubrium_core_qa_children`, `zubrium_core_qa_cancel`, `zubrium_core_qa_stale_capability`, `zubrium_core_qa_retry`, `zubrium_core_qa_join`, `zubrium_core_qa_delayed`, `zubrium_core_qa_restart`, `zubrium_core_qa_restart_pending`, `zubrium_core_qa_takeover`, `zubrium_core_qa_retention`, `zubrium_core_qa_dependency`, `zubrium_core_qa_dependency_wait`, `zubrium_core_qa_exhausted`, `zubrium_core_qa_coordinator_lifecycle`, and `zubrium_core_qa_owner_result_r242-workerops-20261205`.
- Run-only paths under the verified shared QA mount: private env `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-r242-workerops-20261205.env`; Docker config `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-docker-config-r242-workerops-20261205`; Atlas wrapper `/Users/docup/Projects/.website-engine-qa-r153-uipol/website-qa-atlas-wrapper-r242-workerops-20261205.py`; run output `/Users/docup/Projects/website engine/output/e2e/r242-workerops-20261205/`; runner temp/cache and test staging are children of the QA mount's `TMPDIR`.
- Cleanup will use only `tests/qa/docker/down.sh r242-workerops-20261205`, then independently verify these exact resources and ports are gone. No existing volume or external bucket is in scope.

## Preflight evidence

- Checkout HEAD is `42026a8f8b1fe05a623d57944d98ff7d54d08f54`, same as `origin/readiness-20261123`; user-owned untracked `.claude/` and `.idea/LanguageServersSettings.xml` are preserved.
- The run-specific project, network, volume, env/config/wrapper paths, and output directory did not exist before the run.
- Ports `55480`, `59158`, `59159` had no listeners. There is 14 GiB free.
- Both pinned worker images are already local: Media `jrottenberg/ffmpeg@sha256:8ec1ee1f6a0fcd37c97725827b6b7832795c9596e3439b8da56d7700d61ae778`; Prerender `website-qa-codex-r153-uipol-prerender@sha256:d488f05a91add90dd176784ac7eaeae05e853cab258d85ad4297f3840c8b0ea1`.
- Existing `wengine-local-20261205-8b2f6c-*` observability stack and its network/volumes are pre-existing and explicitly outside this run's teardown scope.

## Execution and result

- Disposable stack startup succeeded. The registered Website integration suite ran its 6 Go fixtures and their exact expected WEB subtests; all emitted PASS: `TestWebsiteFeatureImportAcceptance/WEB-012`, `TestWebsiteIntegrationPersistenceBoundary/WEB-018`, `TestWebsiteMediaDerivativeAcceptance/WEB-019`, `TestWebsitePageRetirementAcceptance/WEB-022` with `WEB-040/041`, `TestWebsitePrerenderAcceptance/WEB-020` with `WEB-031/032`, and `TestWebsitePublicationFanoutAcceptance/WEB-021` with `WEB-033`. Log: [website-red-integration.log](../../../output/e2e/r242-workerops-20261205/website-red-integration.log).
- An initial focused rerun added Archive cancellation/recovery and passed `TestWebsiteFeatureImportAcceptance/WEB-012/WORKER-ARCHIVE-002`; log: [archive-recovery.log](../../../output/e2e/r242-workerops-20261205/archive-recovery.log).
- A later attempt to rerun the expanded WEB-012 fixture failed immediately on an old idempotency receipt, before the new boundary/recovery subtests ran. That exposed incomplete fixture cleanup (the cleanup prefix omitted `idempotency/`). The test cleanup now removes only run-owned job and receipt keys and re-lists outputs before removing them. This fix is being verified on a newly provisioned run rather than reusing the dirty database.
- Teardown ran only `tests/qa/docker/down.sh r242-workerops-20261205`. Independent checks found no `r242` containers, network, volume, listeners, private env, Docker config, or Atlas wrapper. Existing observability resources were not changed.
