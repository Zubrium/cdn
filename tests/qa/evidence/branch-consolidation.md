# Branch consolidation verification

The initial tested code commit was `74878cf726528951e3091113bdcd2a2311b3079c`,
with Core `3a18190352cb`. The Core pin was subsequently advanced to
`3c0865235e89` for the SQLite writer admission fix; see the final runs below.
The subsequent documentation commit does not change runtime code.

| Input | Expected | Result | Evidence |
| --- | --- | --- | --- |
| `make vet`, `make test`, `make test-full`, coverage, `make build`, `make build-full`, production image | Workspace and full profile succeed | PASS | [Build](https://github.com/Zubrium/cdn/actions/runs/53171558955) |
| `python3 tests/qa/run-persistence-backends.py`, six database/storage combinations | Product and Core race checks pass, resources removed | 6/6 PASS, cleanup PASS | [Native matrix](https://github.com/Zubrium/cdn/actions/runs/53171576178) |
| `python3 tests/qa/run-compose-acceptance.py` on a fresh hosted runner | Full startup, readiness, mTLS sandbox, path-only Router, two inherited pages, publication and cleanup | Deploy 1/1, Router 1/1, pages 2/2, Lighthouse 2/2, cleanup PASS | [Compose](https://github.com/Zubrium/cdn/actions/runs/53171572736) |
| `WEBSITE_QA_FULL_BROWSER=1 python3 tests/qa/run-compose-acceptance.py` | Full browser ledger and WEB-038 | FAIL during setup: `e2e-page` v1 import rejected after 6 attempts; ledger and WEB-038 not reached; cleanup PASS | [Browser rerun](https://github.com/Zubrium/cdn/actions/runs/53172587427) |

Lighthouse on both production artifacts scored performance 1.00, accessibility
1.00, best practices 0.93 and SEO 0.90. The Compose run checked a durable
publication with successful and failed route targets and removed its scoped
containers, network, images, staging and Docker context.

## Final Core pin

Code commit `f4bd09d75c101b0bc22274fc37bf01075ac583ff` pins Core
`3c0865235e89`. The CDN explicitly configures and validates pinned SQL
connections, and maps the pinned resource telemetry lanes.

| Check | Result | Evidence |
| --- | --- | --- |
| Workspace, full profile, coverage, image | PASS | [Build](https://github.com/Zubrium/cdn/actions/runs/53175098899) |
| OpenSpec strict | PASS 30/30 | [OpenSpec](https://github.com/Zubrium/cdn/actions/runs/53175098978) |
| Native persistence and pinned Core race suite | PASS 6/6, cleanup PASS | [Native matrix](https://github.com/Zubrium/cdn/actions/runs/53175102562) |
| Compose deployment, Router, product browser and Lighthouse | PASS 1/1, 1/1, 2/2, 2/2, cleanup PASS | [Compose](https://github.com/Zubrium/cdn/actions/runs/53175098845) |
| Full browser and WEB-038 | Not rerun after final pin; previous run failed during obsolete v1 fixture import | [Browser rerun](https://github.com/Zubrium/cdn/actions/runs/53172587427) |

After archiving the completed budget change, local OpenSpec strict validation
passed 29/29. The archive and report updates do not change runtime code.
