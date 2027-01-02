# Headless CDN acceptance at 297992d

Core pin: `v3.0.0-rc.6`. Core release capacity is a separate gate; the RC is not a stable release.

| Input | Expected | Result | Evidence |
| --- | --- | --- | --- |
| Go workspace, full and Router profiles | Build, tests and vet succeed | PASS | [CDN build](https://github.com/Zubrium/cdn/actions/runs/53286566620) |
| Crico HCL, mTLS, Core, CDN, published Router | Reconcile, publish and restart | PASS 1/1 | [Headless](https://github.com/Zubrium/cdn/actions/runs/53286566603) |
| Private health/readiness and public isolation | Health/readiness 204; four public paths 404 | PASS 4/4 | [Headless](https://github.com/Zubrium/cdn/actions/runs/53286566603) |
| PostgreSQL, SQLite, MariaDB × FS/S3 | Native persistence passes | PASS 6/6 | [Persistence](https://github.com/Zubrium/cdn/actions/runs/53286566608) |
| Public feature pages and HCL | Chromium, Lighthouse, HCL acceptance pass | PASS | [Browser](https://github.com/Zubrium/cdn/actions/runs/53286566712) |
| Published page and Forms session/submit, 20 requests/s for 5 s | Smoke succeeds | PASS | [Product smoke](https://github.com/Zubrium/cdn/actions/runs/53286566614) |
| Disposable Compose resources | No run-owned containers, network, volumes, images, staging or listeners remain | PASS | [Headless cleanup artifact](https://github.com/Zubrium/cdn/actions/runs/53286566603) |

The browser job is separate from the headless runner; its success does not establish the old Admin browser ledger or WEB-038. The product peak and endurance targets are separate from smoke. Physical MultiNode/MultiZone verification remains deferred.
