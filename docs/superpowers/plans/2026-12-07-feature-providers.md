# Feature Providers Implementation Plan

> **For agentic workers:** Implement the checked tasks in this plan in the current checkout. User authorization to execute is already supplied.

**Goal:** Allow a placement feature to consume immutable, explicitly declared APIs from provider feature packages, and prove both a shared UI-kit provider and an anonymous public API provider through Website build and prerender/hydration.

**Architecture:** Keep provider packages in the existing Website feature catalog and retain Core as the only persistence gateway. Version the manifest contract: v2 remains an explicitly placement-only format; v3 declares `kind`, public exports and dependency ranges. Resolve the transitive graph when creating a ready snapshot and store its exact version/digest/API lock on that snapshot. Include the lock and all provider packages in build identity. The browser host imports only the locked dependency closure, validates the public export surface, and gives each placement only its declared provider APIs plus its own AbortSignal. Providers never become page placements. Public API providers may call only manifest-declared HTTPS origins in the browser; prerender stays network-isolated and emits deterministic hydratable markup.

**Tech Stack:** Go Website feature runtime/application, shared prerender contracts, ESM browser host, prerender worker, existing ZIP/catalog pipeline, acceptance fixtures and Go/Node tests.

## Global Constraints

- Do not modify the original dirty checkout; work only in the isolated feature-providers worktree.
- Core remains the only owner of PostgreSQL, S3 and cache. Website stores catalog and immutable snapshot records through scoped Core capabilities.
- No placement can import an undeclared package/export; no provider-only package can be placed on a page.
- A ready snapshot pins exact provider versions, package digests and public API versions. Build and artifact identities include that lock.
- Provider imports are package-level ESM exports; no ambient global, mutable shared store, arbitrary URL, secret, credential, or server-side network access.
- Public API providers are anonymous HTTPS-only. Browser CSP uses only exact origins from the locked dependency closure; prerender makes no external requests.
- Existing v2 manifests are placement-only by their versioned schema. Do not infer provider metadata or invent compatibility aliases.

## Review Focus

- Unknown manifest fields, invalid kind/API versions, missing provider exports, placement of provider packages and dependency cycles/conflicting ranges fail closed.
- Resolution is deterministic, transitive, preserves a compatible prior lock, and locks package digest plus API version.
- Snapshot canonical digest/revision, build-input digest and prerender plan agree on the same lock.
- Two consumers can use one UI-kit provider without a provider placement; SSR output is hydratable.
- Two consumers can use one public API provider; calls are anonymous, HTTPS-origin bounded and canceled with the calling placement signal; prerender HTML does not depend on network responses.
- Missing package/export, undeclared imports, API-version mismatch, digest drift and invalid origin fail before publication/render.

---

### Task 1: Versioned provider manifest contract

**Files:** `engines/website/features/runtime/abi.go`, provider manifest/ZIP tests, feature runtime spec.

- [x] Add tests for v2 placement-only behavior; v3 placement/provider parsing; strict dependencies/exports/API version; provider-only no-placement rules; invalid public API origins/secrets; and rejection of undeclared/duplicate exports.
- [x] Implement explicit manifest v2/v3 schemas without weakening strict JSON validation.
- [x] Define a precise public provider API shape and version compatibility semantics used by both Go validation and runtime host.
- [x] Run focused runtime tests and verify contract results.

### Task 2: Immutable transitive lock on snapshots

**Files:** `engines/website/features/runtime/dependencies.go`, Website snapshot contracts/application, catalog readers, snapshot tests.

- [x] Add resolver tests for provider kind/API compatibility, transitive closure, incompatible ranges, cycles, deterministic order, preserved prior locks and digest drift.
- [x] Resolve dependencies from ready catalog manifests before a new snapshot becomes ready; persist canonical lock entries on snapshot.
- [x] Include the lock in snapshot digest and validate it on reads. Interpret legacy v2 snapshots only through their explicit v2 placement-only schema.
- [x] Reject removal/replacement of a pinned provider while a ready snapshot references it according to current catalog retirement policy.

### Task 3: Build input and prerender contract

**Files:** `pkg/contracts/prerender/contract.go`, Website build input/plan resolvers, application tests.

- [x] Add contract tests for provider package kinds, dependency closure, lock/package/API digest mismatches, missing packages and provider placements.
- [x] Load exact locked providers, include them in the deterministic package and dependency-lock digests, and validate every consumer declaration against the lock.
- [x] Pass provider metadata to prerender while keeping placements limited to placement-kind features.
- [x] Verify target feature manifest and dependency closure remain immutable across build retries.

### Task 4: Scoped browser provider runtime and SSR/hydration

**Files:** `pkg/featurehost/runtime.mjs`, embedded-host tests, `workers/prerender/render_plan.go`, prerender worker fixtures/tests.

- [x] Add runtime tests for exact provider imports, declared exports only, independent consumer scope, provider init once per artifact, AbortSignal forwarding, async API cancellation and failure isolation.
- [x] Load provider ESM modules from content-addressed artifacts, validate exported names/versioned API surface, and pass immutable scoped APIs to consumer lifecycle as a typed argument.
- [x] Ensure render/hydrate use the same provider closure; prerender sandbox routes all network to verified local files.
- [x] Add stable UI-kit provider plus two consumers and anonymous public API provider plus two consumers as real ZIP acceptance fixtures; test SSR-host render, browser-host hydration and network/error/cancel behavior.

### Task 5: Specs, acceptance evidence and verification

**Files:** module OpenAPI only if contract changes require it, runtime/product specs, `tests/ACCEPTANCE-MATRIX.md`, active TODO and `docs/QA_REPORT.md`, evidence files.

- [x] Define independent provider input/result scenarios and denominator before marking unit/contract outcomes.
- [x] Run focused Go and Node tests; run `test`/`vet`/`build` separately for each affected Go module and Admin typecheck/test/build/ESLint.
- [x] Update specs and status from current-checkout evidence.
- [ ] Run the production Docker/mTLS sandbox, publish the immutable artifact through Router CAS and verify it in a real browser; no run-scoped executor/image was available, so this remains open.

**Completion rule:** Both provider types pass manifest validation, shared snapshot lock, build-plan and host render/hydration unit contracts. Keep overall provider production acceptance open until the pinned Docker/mTLS worker and Router/browser E2E scenario passes with current evidence.
