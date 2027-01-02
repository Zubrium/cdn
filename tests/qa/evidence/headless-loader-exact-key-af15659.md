# Single-part Loader lookup, af15659

Core `v3.0.0-rc.6`, Crico `v0.1.2`. Same 50/20/10/10/5/5 mix and
68-byte PNG as the [previous calibration](headless-shard-calibration-c2d94d9.md).
Each stage: 60 s after 30 s warmup, four databases on one hosted runner.
Normal HTTP p95/p99 <= 100/250 ms; upload <= 1000/2000 ms; errors <= 0.1%.

| Run | Backend | Offered | Successful RPS | Errors | Upload p95/p99 ms | Result |
|---|---|---:|---:|---:|---:|---|
| [53312964000](https://github.com/Zubrium/cdn/actions/runs/53312964000) | SQLite 4 | 18000 | 300.00 | 0 | 47 / 75 | PASS |
| [53312960889](https://github.com/Zubrium/cdn/actions/runs/53312960889) | PostgreSQL 4 | 36000 | 562.15 | 2271 | 4561 / 4636 | FAIL |

The PostgreSQL failures were generator queue rejections, not HTTP failures.
Single-part lookup now uses its exact key and validates the stored record;
multipart lookup remains ordered and complete. Unit, race, vet and build
passed with the test overlay. These short calibrations are not peak or
endurance acceptance. Both runs retained cleanup evidence.

[53312967145](https://github.com/Zubrium/cdn/actions/runs/53312967145) failed
preflight because a rate was supplied to the fixed diagnostic profile; no
workload ran. Cleanup passed. Diagnostic reruns omit the rate.
