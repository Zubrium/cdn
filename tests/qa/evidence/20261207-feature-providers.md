# Feature-provider acceptance evidence — 7 December 2026

## Scope and runtime contract

The original focused evidence was collected in isolated worktree
`/Users/docup/.codex/worktrees/feature-providers/website engine`, base commit
`5493dc9` plus the then-current working tree, before the change was committed.
Post-merge verification on `dev_v2` is recorded below.

A page can contain only `placement` packages. Each placement declares provider
dependencies in its format-v3 manifest, including a stable version range, exact
provider API version and the exports it uses. Website resolves the transitive
provider graph before accepting a snapshot and stores an ordered lock of exact
provider versions, package digests and API versions in that snapshot. Build
inputs include the same lock; the worker rejects missing, extra or changed
packages. Provider packages never become placements.

At render time one feature host is created for the route artifact. It loads the
locked provider modules once, exposes only the consumer's declared exports and
shares that provider instance across placements. A UI-kit provider can render
and hydrate each separate placement root. An API provider can expose browser
methods backed by `publicFetch`, which allows anonymous HTTPS GET/POST to its
exact declared origins, accepts only `Accept`/`Content-Type` headers, omits
credentials and forwards the calling placement's `AbortSignal`. External API
responses are browser-only: prerender has no external network, so initial HTML
must not depend on them.

## Independent scenarios

The focused unit/contract denominator is **9 independent input/result
scenarios; 9/9 PASS**. This denominator excludes production Docker sandbox and
live Router/browser E2E.

| ID | Input and expected result | Evidence |
| --- | --- | --- |
| PROVIDER-MANIFEST-001 | Validate v2 placement-only and v3 placement/provider packages; reject invalid role, dependency, export, origin or ZIP before import. | `TestManifestV2RemainsExplicitlyPlacementOnly`, `TestManifestV3ProviderAndConsumerContracts`, `TestManifestV3RejectsInvalidProviderAndDependencyContracts`, `TestFeatureProviderFixturesAreValidPackages`; six fixture ZIPs pass `PreflightArchive`. |
| PROVIDER-RESOLUTION-001 | Resolve UI-kit, API provider and transitive dependencies; reject cycles, impossible/conflicting ranges, API/export mismatch and digest drift; retain a compatible prior lock. | `TestDependencyResolverPinsVersionsDigestsAndAPIs`, `TestDependencyResolverRejectsUnsafeClosures`, `TestDependencyResolverPinsTransitiveClosureAndChecksExportSurface`. |
| PROVIDER-SNAPSHOT-001 | Snapshot one placement that consumes UI-kit and API provider, with transitive UI-core; preserve compatible versions on the next child and reject a missing provider before writing. | `TestSnapshotLocksProviderClosureAndRetainsCompatibleVersions`, `TestSnapshotRejectsUnresolvedProviderBeforeWritingSnapshot`. |
| PROVIDER-PRERENDER-001 | Submit a complete locked package closure, then corrupt package kind, lock/digest/API/range/export, dependency closure or package presence. | `TestValidatePlanAcceptsPinnedProviderClosureAndRejectsInvalidGraph`, `TestValidatePlanRequiresCompletePinnedFeatureAndContentInputs`. |
| PROVIDER-WORKER-001 | Prepare a route render plan containing an API provider. | `TestPrepareRenderIncludesPinnedProvidersForSSRAndHydration` verifies the content-addressed package URL, placement key, same package registry in bootstrap and exact-origin CSP. |
| PROVIDER-UIKIT-001 | Two placements render and hydrate through the same fixture UI-kit provider. | Lifecycle host tests verify the shared instance, independent roots, event binding and disposal; fixture packages are also ZIP-preflighted. |
| PROVIDER-API-001 | Two placements call one fixture API provider on allowed and disallowed endpoints. | Lifecycle host tests verify one provider initialization, two allowed mocked requests, no third request for an undeclared origin, and omitted credentials. |
| PROVIDER-CANCEL-001 | Cancel a pending API call by disposing its placement; try to complete a late call. | Lifecycle host tests verify signal forwarding, request abort and rejection of late results. |
| PROVIDER-ADMIN-001 | Decode v3 dependencies/provider metadata and select a page package from a registry containing a provider. | Admin API schema test accepts valid v3 and rejects malformed metadata; `keeps provider libraries out of the page placement selector` passes. |

## Commands and results

The `tests/go` acceptance overlay maps the external Go test files into packages
inside this checkout. No QA/database environment variables were present.

For each module below, the following commands passed from the module directory:

```text
go test -count=1 -overlay=/tmp/website-engine-feature-providers-20261207-red/overlay.json ./...
go vet -overlay=/tmp/website-engine-feature-providers-20261207-red/overlay.json ./...
go build -overlay=/tmp/website-engine-feature-providers-20261207-red/overlay.json ./...
```

- `engines/website`: 3/3 commands PASS.
- `pkg/contracts`: 3/3 commands PASS.
- `workers/prerender`: 3/3 commands PASS.
- `main`: 3/3 commands PASS.
- `main` again with `-tags=full`: 3/3 commands PASS.
- Total: **15/15 Go commands PASS**. Final Go tests were rerun after the provider snapshot and worker fixtures were finalized.

From `frontend/`:

| Command | Result |
| --- | --- |
| `pnpm --filter @website-engine/admin typecheck` | PASS |
| `pnpm --filter @website-engine/admin test` | PASS, **333/333 tests**, **71/71 files** |
| `pnpm --filter @website-engine/admin build` | PASS |
| `pnpm lint` | PASS, zero ESLint warnings |

Additionally `node --check pkg/featurehost/runtime.mjs`,
`node --check workers/prerender/runner.mjs` and `git diff --check` passed.
Vitest emits existing React `useLayoutEffect` server-render warnings from
unrelated Admin page tests; the suite exits successfully.

## Environment limits

No database, bucket, Docker context/container/network/volume, Router listener or
external API was created or used. The required run-scoped
`WEBSITE_QA_PRERENDER_*` and `WEBSITE_TEST_SANDBOX_DOCKER_*` settings were
absent. Therefore this run does not claim production Docker/mTLS execution,
immutable artifact publication via Router CAS, live backend CORS behavior or
real-browser E2E. Those remain open and are excluded from the 9/9 result.

The Admin production build generated the new assets and updated the tracked
`pkg/static/dist/index.html`; it is kept synchronized with those ignored assets
in this worktree. A full-profile test initially returned 404 after a QA-only
attempt to restore the old index; rebuilding the Admin restored alignment, and
the full-profile test/vet/build then passed. `main/Dockerfile` and
`.github/workflows/core.yml` rebuild the Admin assets from source. Generated
assets and installed dependencies remain confined to that isolated worktree.

## `dev_v2` integration revalidation — 8 December 2026

After merging with the Website document-shell and page-template changes, both
the shell pin/tree and the provider closure were exercised together. The
acceptance overlay remained
`/tmp/website-engine-feature-providers-20261207-red/overlay.json`.

| Module | Commands | Result |
| --- | --- | --- |
| `engines/website` | `go test -overlay=$OVERLAY -count=1 ./...`; `go vet -overlay=$OVERLAY ./...`; `go build -overlay=$OVERLAY ./...` | 3/3 PASS |
| `pkg/contracts` | Same three commands | 3/3 PASS |
| `presentation/admin/sites` | Same three commands | 3/3 PASS |
| `workers/prerender` | Same three commands | 3/3 PASS |
| `main` | Same three commands | 3/3 PASS |
| `main` with `-tags=full` | Same three commands with `-tags=full` | 3/3 PASS |

Total Go result: **18/18 commands PASS**. `TestPlanWirePinsDocumentShellRevisionDigestAndTree`
and `TestValidatePlanAcceptsPinnedProviderClosureAndRejectsInvalidGraph` passed
in the contract suite, proving the merged plan keeps both pin sets and rejects
an invalid provider graph.

From `frontend/`, Admin typecheck, test (**350/350 tests in 73/73 files**),
build and ESLint all passed (**4/4 checks**). The production build refreshed
`pkg/static/dist/index.html`; both referenced JS/CSS files existed in the local
build output. `node --check` passed for `pkg/featurehost/runtime.mjs` and
`workers/prerender/runner.mjs`.

This revalidation did not create or use a database, bucket, Docker resource,
Router listener or external API. Production Docker/mTLS execution and a live
Router artifact browser smoke therefore remain unverified; they are not counted
as passing scenarios.
