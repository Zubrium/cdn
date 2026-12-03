# Production Prerender Implementation Plan

> **For agentic workers:** Execute inline in the current checkout. Follow the test-first steps below; preserve all existing user changes and durable data.

**Goal:** Build locale-pinned, hydratable Website artifacts from the real feature ZIPs, Content publication, design tokens, and media, then activate them through the existing Router CAS workflow.

**Architecture:** Website resolves immutable inputs through its Core and typed Content capabilities and emits a versioned plan. The Prerender worker runs the target `static-lifecycle` ABI in a no-network, resource-limited Node/Playwright sandbox, writes verified immutable files through Core, and returns a manifest. Outer composition validates the complete artifact before Router CAS. No worker calls Website or Content directly.

**Tech Stack:** Go modules in `go.work`, Core scoped record/file capabilities, Coordinator durable tasks, pinned container image, Node/Playwright, Chromium, existing Website runtime and design-token compiler, Admin and Router contracts.

**Spec:** `spec/engines/website/SPEC-website-engine.md`, `spec/engines/website/features/SPEC-feature-runtime.md`, `spec/engines/website/SPEC-public-server-rendering.md`, `spec/engines/website/SPEC-static-site-artifact.md`, `spec/engines/website/SPEC-design-tokens.md`, `spec/architecture/SPEC-modular-platform.md`, `spec/workers/SPEC-workers.md`.

## Global Constraints

- Accept only the `static-lifecycle` ABI and its declared `render`, `hydrate`, `update`, and `dispose` exports.
- Core alone owns PostgreSQL, S3, immutable files, and shared cache; consumers use scoped capabilities.
- Coordinator owns durable workflow state; workers never call engines directly.
- The prerender sandbox has no network, shell, credentials, or writable root filesystem; configured resource limits are enforced by the kernel.
- User-visible HTML is hydratable and escaped; one page-level `<main>`, ordered non-nested placement roots, and no feature-owned route selection.
- Every input that can change rendered output is pinned into build identity. Failed or stale results cannot replace the active Router artifact.
- Integration and browser checks use only run-scoped disposable PostgreSQL/S3/container resources.

## Review Focus

- Old queued render-plan tasks during a deployment: retain an explicit versioned path or fail them without activating output.
- Feature import graph, relative ESM imports, CSS and assets: reject undeclared or missing files before artifact creation.
- Content publication changes while a build runs: preserve its pinned records and reject stale activation.
- Private media, denied file grants, and malformed MIME/checksum: do not expose or package bytes.
- Sandbox timeout, cancellation, worker crash, and partial Core writes: no partial manifest or Router switch; clean only run-owned temporary files.

---

## Task 1: Version the render-plan input boundary

**Files:** `pkg/contracts/prerender/contract.go`, `workers/prerender/validation.go`, `tests/go/pkg/contracts/prerender/`, `tests/go/workers/prerender/`.

- [x] Add failing contract tests for a complete placement plan: pinned feature identity/manifest/files, argument values, public Content projection, route projection and bounded assets. Theme/media files share the typed immutable asset reference contract.
- [x] Run the new tests and confirm they fail before plan fields/validation are added.
- [x] Define explicit `render-plan/v4`; v3 and older plans fail validation before child output can be activated. Durable replay/restart acceptance for queued pre-v4 tasks is still required before release.
- [x] Validate duplicate JSON keys in the worker envelope, canonical feature/asset paths, declared runtime entry/styles, duplicate placements, MIME/digests, worker input byte/file limits and secret-like context keys. Nested import graph and complete asset-reference validation still require the runner/package stage.
- [ ] Run `go test ./...`, `go vet ./...`, and `go build ./...` from `pkg/` and `workers/prerender/`.

## Task 2: Resolve immutable Website build inputs

**Files:** `engines/website/application/build_input.go`, `engines/website/application/build_workflow.go`, `engines/website/application/design_system.go`, typed `pkg/contracts` Content projection operations, `main/internal/composition/content_component.go`, `main/internal/composition/website_component.go`, Website application tests.

- [ ] Add failing tests for two Content publications with a draft between them: resolving the earlier revision returns its immutable records and selections, and the later revision changes build identity.
- [ ] Add failing tests for placements pinned to actual ready feature versions, exact Core asset IDs/digests, v2 design theme, WOFF2/logo, and canonical media derivatives.
- [ ] Resolve feature ZIP assets and published Content only through scoped Core/typed DataBus capabilities; never trust caller-provided file paths, content values, token definitions, or media profiles.
- [x] Add unit coverage for a ready pinned feature manifest/file reference, published collection selection projected through typed JSON Pointer bindings, v2 token CSS, stale Content pin rejection, and queued build recovery using the persisted immutable plan.
- [ ] Build a deterministic, size-bounded plan and prove any output-affecting input change alters its digest.
- [ ] Run Website module checks and composition contract suites.

## Task 3: Execute `static-lifecycle` in the production sandbox

**Files:** `workers/prerender/sandbox.go`, `workers/prerender/worker.go`, a fixed embedded Node/Playwright runner, `main/internal/config/config.go`, `main/config.example.yaml`, worker tests and Docker image documentation.

- [ ] Add failing sandbox tests that reject images missing the pinned Node/Playwright/Chromium runner contract, and verify no `/bin/sh` or shell command is launched.
- [ ] Replace shell-based probe/render with a fixed Node/Playwright process and explicit argv; verify sandbox seccomp, capabilities, cgroups, read-only root, no network, browser version, timeout and cancellation from inside the exact container.
- [ ] Wire scoped Core stream reads into `DockerWorker.Render`; the independent `LoadPlanInputs` helper verifies returned metadata and actual bytes, but production Render does not call it yet.
- [ ] Extract only prevalidated feature assets into private run-owned staging. Execute feature `render` against one empty root per placement, isolate failures, and produce semantic server markup; never fetch external API responses during prerender.
- [ ] Verify the browser runtime later invokes `hydrate` on the same markup without replacing it; exercise `update`/`dispose`, cancellation and sibling-placement isolation in browser tests.
- [ ] Confirm every temp directory and container is removed after success, error, deadline, cancellation, and worker shutdown.
- [ ] Run `go test ./...`, `go vet ./...`, and `go build ./...` from `workers/prerender/` and `main/`.

## Task 4: Package complete immutable artifacts

**Files:** `pkg/contracts/prerender/contract.go`, `engines/website/features/design/theme.go`, `engines/website/render/page.go`, `engines/website/render/page.tmpl`, `main/internal/composition/publication_workflow_full.go`, artifact tests.

- [ ] Add failing tests that build a real feature ZIP into HTML, content-addressed JS/CSS, design-token CSS, WOFF2, logo, and referenced media with verified checksums.
- [ ] Emit one full document with escaped metadata, one `<main>`, ordered non-nested placement roots, inert JSON bootstrap and content-addressed runtime assets.
- [ ] Verify every Core file's observed MIME, size and SHA256 against the manifest before returning a ready result; no partial manifest becomes activatable.
- [ ] Keep output immutable and make Router CAS the only activation step. A stale input or any failed asset check preserves the previous target artifact.
- [ ] Run Website, `pkg/contracts`, Router, and main publication tests.

## Task 5: Full disposable acceptance and evidence

**Files:** `tests/go/main/cmd/zubrium/website_feature_prerender_acceptance_test.go`, `tests/qa/website-scenarios.json`, `tests/qa/scenario-ledger.py`, `tests/qa/test_scenario_ledger.py`, `tests/ACCEPTANCE-MATRIX.md`, `docs/QA_REPORT.md`, `docs/TODO-admin-snapshots-content-files.md`.

- [ ] Run WEB-030 through WEB-032 on a newly named disposable PostgreSQL/S3/container stack and record exact DB, ports, bucket, volumes, and temp paths before cleanup.
- [x] Permit `test_file: null` and `test_symbol: null` only when both coverage and execution are blocked; test the validator so missing implementation is visible without a fake test mapping.
- [ ] Verify actual ZIP import, old/new pinned Content publications, theme v2 CSS, WOFF2/logo/media, hydrated markup, retries, stale CAS, restart and cleanup.
- [ ] Run every relevant Go module's `go test ./...`, `go vet ./...`, `go build ./...`; run full-profile checks from `main`; run Admin typecheck, tests, build, ESLint, and the isolated browser flows.
- [ ] Update the acceptance ledger and QA report only from fresh output; keep blocked scenarios in the denominator.

## Evidence ledger

| Date | Task | Evidence | Result |
| --- | --- | --- | --- |
| 2026-11-30 | Source/spec review | `RenderPagePlan` formerly emitted a diagnostic `<pre data-config>` document; the workflow had no complete feature/content/assets plan, and the worker used `/bin/sh` + Chromium `--dump-dom`. `render/page.go` and the browser lifecycle host were not wired into production build. | Confirmed implementation gap. The diagnostic body was removed; route/page metadata and placement identities are projected structurally, but the complete trusted resolver and lifecycle runner are still absent. |
| 2026-11-30 | Render plan v4 contract | RED: new contract tests failed on absent `PlacementPlan`, `FeaturePackage`, `ContentProjection`, and asset types. GREEN: `go test -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./contracts` from `pkg/`; `go test -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./...` from `workers/prerender/`; `go test -count=1 -tags=website_acceptance -overlay=/tmp/website-engine-prerender-overlay.json ./application ./workflow` from `engines/website`. | At that checkpoint, contract tests passed, including old v3 rejection, pinned package digest binding, path/MIME/secret/placement validation and aggregate file limits. The producer was incomplete at that checkpoint. The later resolver work and its current evidence are recorded in the next row. No PostgreSQL/S3/container acceptance was run. |
| 2026-11-30 | Trusted plan resolver and JSON Pointer bindings | `go test -count=1 -tags=website_acceptance -overlay=/tmp/website-engine-prerender-overlay.json ./application ./workflow ./features/runtime ./render` from `engines/website`; `go test -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./contracts/...` from `pkg`; `go test -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./...` from `workers/prerender`; `go test -count=1 -tags=full -overlay=/tmp/website-engine-prerender-overlay.json ./internal/contentbridge ./internal/composition` from `main`; full-module `go vet`/`go build` for Website, pkg, Prerender and `main -tags=full`. | All four targeted test commands pass; vet/build pass for the four named modules. Website plan resolver checks pinned feature manifests/digests and Core metadata, published Content projection and bindings, model revision/digest, and design CSS. Durable queued builds persist the exact plan before Coordinator Start and replay it after acknowledgement loss. JSON Pointer is now used consistently for `dataInputs[].fields[].path` and structural binding paths. Limits: no Core byte reads, media derivative resolution, ZIP extraction, production lifecycle runner, artifact writes or disposable v4 PostgreSQL/S3 acceptance; prerender remains fail-closed. |
| 2026-12-01 | Prerender pinned input reader | `go test -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./...` and `go test -race -count=1 -overlay=/tmp/website-engine-prerender-overlay.json ./...` from `workers/prerender`; `go vet -overlay=/tmp/website-engine-prerender-overlay.json ./...`; `go build ./...`. | PASS: tests cover feature+asset reads, exact Core metadata, body SHA-256/size, missing file, mismatch classification and stream closure on cancellation. `LoadPlanInputs` is not wired into `DockerWorker.Render`; production render/sandbox/artifact acceptance remains blocked. |
| 2026-11-30 | Blocked-scenario ledger contract | `python3 -m unittest tests.qa.test_scenario_ledger tests.qa.test_run_test_suite`; `python3 tests/qa/scenario-ledger.py` run separately for each of the 11 configured runner ledgers | 30 Python tests passed; all 11 ledgers validate. WEB-030..032 require both mappings absent and both statuses blocked. |
| 2026-11-30 | Website runtime and ledger contract | RED: `go test ./features/runtime -run '^TestMarshalContextMatchesStaticLifecycleABIWithoutDesignTokens$' -count=1` failed because `FeatureContext` serialized `tokens`. GREEN: `go test ./features/runtime -count=1`; `tests/qa/run-website-red.sh contract`; `tests/qa/run-website-red.sh unit`; `go test ./...` from `engines/website`; `git diff --check` | `TokenValues` removed from public feature context; design token values remain compiled CSS per ABI. Go ledger now allows unmapped scenarios only when both coverage and execution are blocked. Website unit and contract selectors exit 0; ledger denominator 32, 29 executable pass, 3 blocked. Renderer acceptance also verifies that application HTML has no domain-dependent canonical URL. |
| 2026-11-30 | Domain boundary source audit | `rg -n -i "host|domain|canonical|cors|forwarded-host|x-forwarded"` across Router, public presentation, Admin Router UI, config, and Router spec | Active route selection/configuration is path-only. Remaining host references are external-proxy documentation, host-only browser cookie policy, S3 endpoint allowlisting, and explicitly controlled legacy route cleanup; no active Host-based route selection was found. |
| 2026-11-30 | Sandbox image ruling | Official [Playwright Docker docs](https://playwright.dev/docs/docker) and [release notes](https://playwright.dev/docs/release-notes); `docker buildx imagetools inspect mcr.microsoft.com/playwright:v1.64.1-noble` | Use the official v1.64.1 Noble multi-arch base pinned at index digest `sha256:2f05f8a734509a7b3f26a912639488ee08f58a7b292d14d62271bcff9038768f`; amd64 and arm64 manifests are both present. Build a project image with the matching `playwright@1.64.1` package locked separately, publish it, and configure its resulting immutable digest. The official image supplies browsers/system dependencies but not the Node package. Cost: release setup must build and publish this dedicated worker image. |
