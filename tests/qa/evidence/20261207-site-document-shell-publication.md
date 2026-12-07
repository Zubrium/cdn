# Website global document shell — QA evidence

Date: 7 December 2026
Checkout: `/Users/docup/Projects/website engine`, branch `dev_v2`, HEAD `5493dc9` plus dirty worktree.
Initial scope result at this report's first run: **7/9 scenarios PASS**. The two
then-unrun persistence scenarios subsequently passed in the linked
[integration follow-up](20261207-site-shell-integration.md); the combined
current shell result is **9/9**. The table below preserves what the initial
browser/static run did and did not verify.

## Behavior and scenario results

The Website document shell is a system-wide visual tree. Page SEO remains in
page settings; CSP, runtime assets, root document nodes, and feature-placement
markers remain system-owned. Saving creates a versioned draft. Explicit publish
pins one saved revision and fans out to configured route targets. Each Router
activation has independent CAS; the prior artifact remains until its own CAS
succeeds. The Admin shows per-target results and retry controls.

| ID | Input and expected result | Actual result |
| --- | --- | --- |
| SITE-SHELL-001 | Render a safe ordered head/body tree with escaped text, SEO, placement markers, and verified assets; reject unsafe markup before output. | PASS: `pkg/render` tests cover ordering/escaping, exact route-scoped asset mapping with SRI, missing verified mapping, and invalid tree output. |
| SITE-SHELL-002 | Start at explicit revision 0; save, replay the same idempotency key, then send stale revision and invalid tree. | PASS: Website application tests confirm the saved draft changes but published pointer does not; replay adds no write; stale/invalid requests do not mutate records. |
| SITE-SHELL-003 | Exercise unauthenticated/authorized reads, ETag, invalid and valid save, publish, status, and retry. | PASS: Admin Sites HTTP test confirms 401, ETag, no write on validation error, required revision/key, exact pinned publication status and retry parameters. |
| SITE-SHELL-004 | Prepare a route build with a pinned shell revision/digest, tree, and CSS bytes. | PASS: prerender test confirms exact CSS checksum/path/SRI and hydratable feature markup; absent verified asset mapping is rejected. |
| SITE-SHELL-005 | Publish configured shell targets, replay publication with changed inputs, retry with matching/mismatching shell digest. | PASS: publication service unit test confirms stable durable run, pinned revision/digest, status listing, digest conflict, and idempotent retry. This is not a PostgreSQL/S3 run. |
| SITE-SHELL-006 | In Admin, reorder and edit the visual tree, inspect preview, cancel navigation with unsaved edits, then show partial publication failure and retry. | PASS in Playwright with isolated in-memory API fixtures. Writes were intercepted; mocked write requests carried the 43-character CSRF header. Screenshot at 390px is `20261207-site-document-shell-mobile.png`. |
| SITE-SHELL-007 | Cancel a CSS replacement, filter verified JavaScript from CSS/text, select alternate CSS, then inject a search 503. | PASS in a second isolated Playwright context: cancel preserved old ID `11111111`; script list contained only `verified.js`; after choosing `alternate.css`, injected 503 displayed the retryable error state and closing the picker preserved ID `22222222`. `pageerror` count was 0. Console/network 503 errors were intentional fixtures. |
| SITE-SHELL-008 | On disposable PostgreSQL/S3, fan out a shell publication to multiple configured route/locale targets, fail one target, retry it, and verify previous artifact retention. | NOT RUN in this initial report. The later disposable run is PASS in the [integration follow-up](20261207-site-shell-integration.md). |
| SITE-SHELL-009 | Publish a newer shell while a build pinned to an older revision is running; old activation must fail as stale without changing Router artifact or slot revision. | NOT RUN against persistence in this initial report. It was later executed as `SITE-SHELL-STALE-001`; see the [integration follow-up](20261207-site-shell-integration.md). |

## Commands and verification

The following module checks were run from each module directory on this source
tree. `tests/go/` adds tests to the separately built Go modules through the
generated overlay; `-count=1` disables test-result reuse:

| Module | Commands | Result |
| --- | --- | --- |
| `pkg/` | `go test -count=1 -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`; `go vet -overlay=/tmp/website-shell-prerender-overlay-final.json ./...`; `go build -overlay=/tmp/website-shell-prerender-overlay-final.json ./...` | PASS |
| `engines/website/` | Same three commands with `./...` from `engines/website/` | PASS |
| `workers/prerender/` | Same three commands with `./...` from `workers/prerender/` | PASS |
| `presentation/admin/sites/` | Same three commands with `./...` from `presentation/admin/sites/` | PASS |
| `main/` | Default `go test -count=1 -overlay=... ./...`, `go vet -overlay=... ./...`, `go build -overlay=... ./...`; same three with `-tags full` | PASS, 6/6 commands |

Additional focused checks: shell application, renderer, prerender pin, publication
retry, composition static allowlist, and OpenAPI contract selectors passed. The
website acceptance packages were compiled with full acceptance build tags and
`-run '^$'`; this confirms compilation only, not the two live scenarios.

Fresh worker-only acceptance follow-up on the current checkout used a temporary
Go overlay mapping all seven `tests/go/workers/prerender/*_test.go` files into
the module package. `go test -v -count=1 -overlay=<temporary overlay> ./...`
reported **26/27 top-level tests PASS and 1/27 SKIP**; `go vet
-overlay=<same temporary overlay> ./...` passed. The exact document-shell tree
and verified CSS asset test passed. The only skip was
`TestDockerWorkerPublishesPinnedLifecycleArtifact`, which requires a separately
built, digest-pinned disposable image and mTLS executor; that production worker
execution was not claimed by this follow-up. Python `TemporaryDirectory`
removed the overlay after the commands completed.

Admin from `frontend/`:

- `pnpm --filter @website-engine/admin typecheck` — PASS.
- `pnpm --filter @website-engine/admin test` — PASS, **339 tests / 73 files**.
- `pnpm lint` — PASS.
- `pnpm --filter @website-engine/admin exec vite build --config vite.config.ts
  --outDir /tmp/website-admin-shell-build-20261207-final` — PASS. This preserves
  the tracked static runtime bundle. The final output directory was then
  removed by an exact-path cleanup and verified absent; the earlier
  `/tmp/website-admin-shell-build-20261207` remains from the previous check.
- `python3 tests/qa/scenario-ledger.py tests/qa/website-scenarios.json` —
  at the initial evidence snapshot: **45/45 covered, 0 gaps, 0 blocked;
  44 pass, 1 not_run**. The one then-unrun scenario was `SITE-SHELL-STALE-001`;
  its later execution is recorded in the [integration follow-up](20261207-site-shell-integration.md).

The screenshot was inspected at its native 390px width. The prior editor flow
also checked the responsive viewport for horizontal overflow, keyboard
reordering, local preview, unsaved confirmation, partial publication results,
and retry. The browser evidence is mock API evidence; it does not claim that
the Admin/API, Core, Coordinator, or Router backend was live.

## Disposable resource inventory and cleanup

| Resource | Exact identity | Result |
| --- | --- | --- |
| Checkout under test | `/Users/docup/Projects/website engine`, `dev_v2`, HEAD `5493dc9` | Confirmed; existing changes preserved. |
| Admin Vite | `127.0.0.1:52947`, command session `25830` | Stopped with Ctrl+C; `lsof -nP -iTCP:52947 -sTCP:LISTEN` returned no listener. |
| Vite API proxy target | `127.0.0.1:52948` | No process was listening; Vite log recorded `ECONNREFUSED`; Playwright intercepted all tested API requests. |
| Browser contexts | `website-shell-media-qa-20261207`, `website-shell-media-qa-final-20261207` | Both QA tabs closed. The pre-existing user tab at `127.0.0.1:18180` was left open and untouched. |
| Browser fixtures | synthetic principal and files with IDs `1111…`, `2222…`, `3333…`, `4444…` | In-memory only; no server write or persisted data. |
| Go overlay | `/tmp/website-shell-prerender-overlay-final.json` | Generated for Go test builds; removed by exact-path cleanup after confirming it was the documented regular file, then verified absent. |
| Admin build output | `/tmp/website-admin-shell-build-20261207` (2,788,691 bytes) | Generated by the documented shell QA run; removed with an exact-path cleanup after confirming it was a regular directory, then verified absent. No source or tracked bundle was removed. |
| Persistence/containers | PostgreSQL, S3 bucket, Docker context/container/network/volume, VM | None created or contacted for this browser run. |

Runtime discovery was read-only. Docker contexts all pointed to local Unix
sockets; the current OrbStack context and other pre-existing contexts were left
untouched. Colima exposed only pre-existing stopped profiles
`codex-r148-routercas` and `codex-r153-uipol`; these were not started. Podman
showed an existing SSH machine connection that was not verified as disposable,
so it was not used. Cloud discovery returned a runnable default without a
repository and a `website` environment tied to ref `main` that is not runnable;
neither can execute this dirty `dev_v2` checkout as requested.

At initial check `df -h .` showed about **725 MiB free**; after profile checks
the final reading was **655 MiB free**. This did not meet the isolated
live-integration storage budget. No existing caches, databases, buckets,
volumes, containers, VMs, Vitasil services, or user data were cleaned up or
modified.

## Remaining acceptance

The initial report's persistence gate was closed by
[site-shell integration run `site-shell-20261207-d6302134`](20261207-site-shell-integration.md).
That evidence does not close the separate Docker/mTLS prerender-worker lifecycle
acceptance or imply release readiness for the wider Website system.
