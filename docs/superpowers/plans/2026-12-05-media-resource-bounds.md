# Media Resource Bounds Implementation Plan

> **For agentic workers:** Execute each step in order and retain the failing test evidence before implementation.

**Goal:** Enforce the explicit pixel, stream, and frame limits required by the worker specification throughout Media configuration and the FFmpeg sandbox.

**Architecture:** Trusted `main` configuration carries the required limits into `core` composition, which passes them to `workers/media`. The worker applies input limits before FFmpeg opens the source and bounds video output frames; it continues to rely on the existing isolated-container CPU, memory, process, byte, timeout, and concurrency controls. Missing limits prevent Media worker initialization.

**Tech Stack:** Go, YAML configuration, FFmpeg 7.1 in the digest-pinned disposable QA image, existing PostgreSQL/S3 acceptance harness.

**Spec:** `openspec/specs/workers/spec.md` — Media explicit resource limits; `AGENTS.md` — no hidden runtime defaults and Core-only persistence ownership.

## Global Constraints

- Media limits come only from trusted startup configuration; request payloads cannot select them.
- No default or fallback limit is introduced.
- FFmpeg executes only in the verified, no-network container already required by the Media worker.
- A failed transformation publishes no derivative and leaves prior field values and files unchanged.
- Disposable QA uses the existing run-scoped r244 resources only.

## Review Focus

- Missing or zero limits prevent Media worker initialization.
- FFmpeg receives pixel and stream caps as input options before `-i`.
- Video transcodes cannot emit more than the configured frame limit; image and poster outputs remain one frame.
- A source exceeding the pixel cap produces no derivative and leaves Core FileSet membership unchanged.
- Configuration reaches the worker unchanged in both production composition and generated E2E configuration.

---

### Task 1: Pin the sandbox argument contract

**Files:**
- Create: `workers/media/sandbox_test.go`
- Modify: `workers/media/sandbox.go`
- Modify: `workers/media/v2.go`

- [x] Add a test that asserts raster and video FFmpeg arguments contain their configured input caps before `-i`, and video arguments include the configured output frame cap.
- [x] Run the worker test and capture the expected failure against the current sandbox.
- [x] Add explicit sandbox limit fields and argument generation; keep output content-type validation independent of sandbox limits.
- [x] Add validation tests for missing and valid resource limits; rerun worker tests.

### Task 2: Wire trusted startup configuration

**Files:**
- Modify: `main/internal/config/config.go`
- Modify: `main/internal/composition/components.go`
- Modify: `tests/qa/run-website-router-e2e.sh`
- Test: `main/internal/config/` and `main/internal/composition/`

- [x] Add required YAML and resolved settings fields for `max_pixels`, `max_streams`, and `max_frames`.
- [x] Reject partially configured Media settings and nonpositive values.
- [x] Pass the validated values unchanged into the sandbox.
- [x] Update the disposable E2E-generated configuration with explicit values.
- [x] Run config/composition and targeted build checks.

### Task 3: Verify the real worker refusal path

**Files:**
- Modify: `tests/go/main/cmd/zubrium/website_media_derivative_acceptance_test.go`
- Modify: `tests/ACCEPTANCE-MATRIX.md`
- Modify: `docs/TODO-observability.md` only if a tracked Media item references these bounds
- Modify: `docs/QA_REPORT.md`

- [x] Add a named independent `WORKER-MEDIA-001` real-sandbox scenario with an image over the configured pixel limit.
- [x] Assert the worker fails closed, creates no derivative, and does not change FileSet membership or the original source.
- [x] Run the scenario in r244 and retain the command and output evidence.
- [x] Update the matrix denominator and QA report only after the run passes.

### Task 4: Refresh relevant verification

- [x] Run `go test ./...`, `go vet ./...`, and `go build ./...` for `workers/media` and `main` from their module directories; `main` also passed each command with `-tags=full`.
- [x] Run the full disposable website integration acceptance suite.
- [x] Preserve the six preexisting `wengine-local-20261205-8b2f6c-*` observability resources.
- [x] Clean up only the exact r244 resources and verify that cleanup.
