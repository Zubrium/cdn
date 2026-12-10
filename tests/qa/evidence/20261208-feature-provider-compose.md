# Feature-provider Compose, Router and browser acceptance

**Result:** `E2E-FEATURE-PROVIDER-001` PASS, one independent end-to-end
scenario; denominator **2/2 published pages, 2/2 Lighthouse routes**.

## Input and expected result

On a fresh full-profile disposable system, import three ZIPs: a shared
`qa-ui-kit@1.0.0` provider exporting `mountButton` and `hydrateButton`, and
`qa-primary-button@1.0.0` plus `qa-secondary-button@1.0.0` placement features
that both declare the provider API dependency. Create two pages, each with both
placements, and publish each page to its own prefix route and `en-US` target.

Each page snapshot should pin only the two placements in `feature_pins` and
exactly one matching provider in `dependency_lock`. Production prerender should
produce immutable route artifacts; Router should serve each document and its
scoped assets; both buttons should server-render, hydrate and activate their
own placement through one provider instance per artifact.

## Environment and command

- Hosted disposable GitHub runner, Compose acceptance run
  [47966512776](https://github.com/Zubrium/cdn/actions/runs/47966512776),
  run ID `r255-compose-47966512776-1`.
- Tested source SHA: `3ed67899ed1f276161398d5bb85e8235df21c263`; product image
  `website-engine-qa/zubrium-full:47966512776-1` was built from this checkout.
  Current `dev_v2` HEAD is `fe41d61`; the only later change is the cleanup
  helper's disposable TLS test fixture, as shown by `git show fe41d61`.
- Workflow commands:
  `python3 -m unittest tests/qa/test_compose_acceptance_helpers.py` and
  `python3 tests/qa/run-compose-acceptance.py`. The latter performs config
  validation, full-profile Compose startup, sandbox preflight and mTLS worker
  execution, readiness, path-only Router smoke, feature import/publication,
  Playwright and Lighthouse.
- Run-owned Docker context `website-qa-r255-47966512776-1`; Compose project
  `website-obs-r255-compose-47966512776-1`; Router listener
  `127.0.0.1:18081`; Admin `127.0.0.1:18080`. Other loopback-only ports were
  PostgreSQL `15432`, Moto S3 `15900`, OpenObserve `15080`, OTLP HTTP `14318`
  and OTLP gRPC `14317`. PostgreSQL used tmpfs and Moto was in-memory.
- Host/container staging path was `/var/lib/zubrium`, with prerender staging
  `/var/lib/zubrium/prerender`; the preflight confirmed the expected mount and
  ownership before the run.

## Actual result

- All three fixture packages imported; both new publication targets switched
  from placeholders and referenced immutable artifacts.
- Both snapshots contain primary and secondary placements plus exactly one
  `qa-ui-kit@1.0.0` lock. The provider SHA-256 digest is identical in both
  snapshots; the provider is absent from page placements.
- Both prefix routes returned HTTP 200 without JavaScript and contained two
  placement roots/buttons. Each page's two buttons reported the same provider
  instance ID. Bootstrap contained two `placement` packages and one `provider`.
- Chromium hydrated both buttons on both routes, clicks set the corresponding
  placement ID, and Playwright recorded zero `pageerror` events.
- The run's generated summary used the broader phrase “without browser
  errors”; the E2E assertion at the tested SHA observes Playwright `pageerror`,
  while Lighthouse separately reports the favicon network 404 below. The QA
  scenario generator has since been narrowed to name the exact `pageerror`
  assertion and retain audit findings separately.
- Lighthouse 12.8.2, for each route:

  | Route | Performance | Accessibility | Best practices | SEO |
  | --- | ---: | ---: | ---: | ---: |
  | `/qa-feature-provider-r255-compose-47966512776-1-a` | 1.00 | 1.00 | 0.96 | 1.00 |
  | `/qa-feature-provider-r255-compose-47966512776-1-b` | 1.00 | 1.00 | 0.96 | 1.00 |

  Both meet the scenario thresholds: performance `>=0.80`, accessibility
  `1.00`, best practices `>=0.90`, and SEO `>=0.90`. Both reports include a
  `404` for the unconfigured `/favicon.ico`, which Lighthouse records as
  `errors-in-console` and explains the 0.96 best-practices score. This is a
  remaining site icon configuration issue; provider SSR, hydration and clicks
  passed. The reports also include non-threshold performance insight audits.

## Cleanup and scope

The run cleanup passed: no project containers or network remained; both
run-scoped named volumes and run images were absent; the staging root, Docker
context and private task root were removed; all listed loopback ports reported
`no-listener`. The workflow evidence records `cleanup_verification=PASS`.

This verifies the feature-provider import → dependency lock → production
prerender → Router artifact → browser lifecycle path for this two-page fixture.
It does not establish release readiness for unrelated Website Engine modules.
