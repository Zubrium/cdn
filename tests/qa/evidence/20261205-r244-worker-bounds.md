# Worker operational acceptance r244 — Archive cleanup and Media resource bounds

## Run scope

- Run ID: `r244-workerops-20261205`, branch `readiness-20261123`, source base `f17aa42a50d474e112ff4e1d810752bec808a135` plus the verified Media limit changes recorded in this evidence.
- PostgreSQL, MinIO, Docker context, exact database names, run-only credentials and paths are listed in the [r244 preflight manifest](20261205-r244-archive-cleanup.md). The acceptance target was only the disposable `website-qa-r244-workerops-20261205` Compose project and its run-owned MinIO bucket.
- Pre-existing `wengine-local-20261205-8b2f6c-*` observability containers/network/volumes were preserved. No Vitasil or other user data was used.
- Media and Prerender images were digest-pinned; Media image: `jrottenberg/ffmpeg@sha256:8ec1ee1f6a0fcd37c97725827b6b7832795c9596e3439b8da56d7700d61ae778`.

## Archive results

- `WORKER-ARCHIVE-001`, `WORKER-ARCHIVE-002`, and `WORKER-ARCHIVE-003` passed in two fresh focused invocations against the disposable r244 PostgreSQL/S3 resources. Exact input/result cases cover configured bounds and one-over rejection; cancellation and durable task recovery; success, malformed ZIP failure, cancellation during a blocked source read, staging cleanup, source deletion after commit, and retained immutable outputs.
- Both runs emitted the exact nested PASS lines and were repeatable: [first run](../../output/e2e/r244-workerops-20261205/archive-cleanup-recovery.log), [repeat](../../output/e2e/r244-workerops-20261205/archive-cleanup-recovery-repeat.log).

## Media resource-bound results

- Configuration rejects a Media worker that omits `max_pixels`, `max_streams`, or `max_frames`; YAML loading and `Resolve` preserve explicit values unchanged. Tests: [configuration](../../output/e2e/r244-workerops-20261205/media-config-tests.log).
- Worker argument tests confirm the pinned FFmpeg receives `-max_pixels` and `-max_streams` before `-i`, caps video output at one frame above the configured limit for validation, and keeps raster/poster outputs to one frame. Missing, nonpositive or overflowing limits are rejected: [worker tests](../../output/e2e/r244-workerops-20261205/media-worker-tests.log), [config tests](../../output/e2e/r244-workerops-20261205/media-config-tests.log).
- The real disposable Media acceptance command, run from `main/` after loading the private r244 environment and exporting the run-scoped `TMPDIR`:

  ```sh
  go test -overlay=/Users/docup/Projects/.website-engine-qa-r153-uipol/r244-workerops-20261205/overlay.json -tags=website_acceptance ./cmd/zubrium -run '^TestWebsiteMediaDerivativeAcceptance$' -count=1 -v
  ```

- The run passed WEB-019 and its named child `WORKER-MEDIA-001`. The real FFmpeg sandbox (1 CPU, 268435456-byte memory cap, 16 PIDs, 4 MiB input cap, configured output cap, 4096 source pixels, 4 streams, 300 video frames) rejected an 80×80 source, a two-stream MP4 under a one-stream limit, and a rendition exceeding a one-byte output limit. Each failure left no derivative, preserved source bytes and FileSet membership, and emptied staging.
- A real ten-frame MP4 was rejected at `max_frames=2` without a derivative; an exact two-frame source succeeded with two output frames, counted by the pinned container's `ffprobe`. Source and FileSet invariants remained intact, so the frame cap cannot silently truncate video.
- Three independent derivatives under `max_concurrency=2` showed exactly two simultaneous processing calls; the third waited, then all three completed and were added to their own FileSets. The scenario also checked effective container CPU, memory, process, network-denial and filesystem limits through the in-container preflight.
- [Media acceptance log](../../output/e2e/r244-workerops-20261205/media-resource-bounds-final.log) records the current checkout result. The SDK emitted checksum-capability warnings for disposable MinIO responses; all worker-level checksum, MIME, size and output assertions passed.

## Current-checkout regression checks

- `tests/qa/run-website-red.sh integration` exited 0 after the final frame-rejection behavior was implemented. All six registered Website fixtures passed: feature import, persistence boundary, media derivative, page retirement, prerender and publication fan-out. The runner verified their declared expected nested WEB IDs. [Full log](../../output/e2e/r244-workerops-20261205/website-red-integration-final.log).
- From `main/`, `go test ./...`, `go vet ./...`, `go build ./...`, and those same three commands with `-tags=full` all exited 0 (6/6). From `workers/media/`, `go test ./...`, `go vet ./...`, and `go build ./...` exited 0 (3/3). Individual logs are in the [r244 run output directory](../../output/e2e/r244-workerops-20261205/).
- `git diff --check` exited 0. Disposable resources remain live only until the exact teardown and post-teardown inventory recorded below.

## Cleanup

`tests/qa/docker/down.sh r244-workerops-20261205` completed with `DOCKER_CONTEXT=colima-codex-r153-uipol` and run-scoped `TMPDIR`. Post-cleanup inspection confirmed the exact two project containers, project network and host listeners on 55482/59162/59163 are absent; no named volumes were created; the private env, Docker config, Atlas wrapper, Go cache and overlay are absent. The six pre-existing `wengine-local-20261205-8b2f6c-*` observability containers retain their exact pre-teardown IDs. [Pre-cleanup inventory](../../output/e2e/r244-workerops-20261205/pre-cleanup-inventory.txt), [cleanup verification](../../output/e2e/r244-workerops-20261205/cleanup-verification.txt). No broad Docker, database, bucket, volume or filesystem cleanup was run.
