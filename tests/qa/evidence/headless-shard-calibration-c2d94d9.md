# Headless shard calibration and upload diagnosis

Baseline CDN `c2d94d9` (the PostgreSQL 8 calibration ran on `39bc571`,
with the same runtime), Core `v3.0.0-rc.6`, Crico `v0.1.2`. GitHub-hosted
Ubuntu, one host per run; PostgreSQL databases share CPU and disk. These runs
do not establish independent physical shard scaling. Each uninstrumented stage
offered the same 50/20/10/10/5/5 mix for 60 s after 30 s warmup. Uploads are
68-byte PNGs. Normal HTTP p95/p99 objectives are 100/250 ms; upload objectives
are 1000/2000 ms; unexpected errors <= 0.1% per operation.

| Run | Backend | Offered | Successful RPS | Errors | Upload p95/p99 ms | Result |
|---|---|---:|---:|---:|---:|---|
| [53307011791](https://github.com/Zubrium/cdn/actions/runs/53307011791) | PostgreSQL 1 | 36000 | 374.53 | 13528 | 6015 / 6109 | FAIL |
| [53307014514](https://github.com/Zubrium/cdn/actions/runs/53307014514) | PostgreSQL 2 | 36000 | 600.00 | 0 | 279 / 491 | PASS |
| [53307016928](https://github.com/Zubrium/cdn/actions/runs/53307016928) | PostgreSQL 4 | 36000 | 411.85 | 11289 | 5467 / 5567 | FAIL |
| [53305677753](https://github.com/Zubrium/cdn/actions/runs/53305677753) | PostgreSQL 8 | 36000 | 600.00 | 0 | 109 / 301 | PASS |
| [53307142315](https://github.com/Zubrium/cdn/actions/runs/53307142315) | SQLite | 18000 | 217.62 | 4943 | 14389 / 14621 | FAIL at 300 RPS |
| [53307144564](https://github.com/Zubrium/cdn/actions/runs/53307144564) | SQLite | 24000 | 240.15 | 9591 | 12763 / 13218 | FAIL at 400 RPS |

The failed PostgreSQL 1/4 and SQLite 300/400 runs recorded generator queue
rejections, not HTTP failures. All run-owned cleanup checks passed. Shared-runner variance
prevents attributing the difference to shard count.

The separate [PostgreSQL 8 peak](https://github.com/Zubrium/cdn/actions/runs/53307146812)
at 600 RPS failed: 414389/540000 successful, 125611 errors, upload p95/p99
5456/5647 ms. The [SQLite peak](https://github.com/Zubrium/cdn/actions/runs/53307148995)
at 200 RPS failed: 141209/180000 successful, 38791 errors, including 6610
upload transport timeouts; upload p95/p99 15010/15016 ms. These are failed
stages on the earlier runtime, not evidence for the direct transfer.

Diagnostic [53308188218](https://github.com/Zubrium/cdn/actions/runs/53308188218)
on `dc38155` failed its 600 RPS gate. Upload p95/p99 was 4711/4758 ms.
The instrumented process accumulated 110.24 CPU seconds over 78.59 s including
setup and drain. The top flat CPU entry was Linux Syscall6 (11.70%); the mutex
profile mostly reported unlock stacks. This identifies pressure, not a proven
single cause. Diagnostic profiling adds overhead and cannot establish capacity.

The bounded direct transfer change removes the Router staging write/read for
known single-part bodies; Loader retains durable staging and checksum checks.
Unknown and multipart streams still stage through Router. Local affected
module test/vet/build, Router/contract race, full main test/vet/build, and
OpenSpec strict validation (34/34) passed. Authorization-before-read, size
mismatch, empty, multipart, failure and replay tests passed. Capacity of the
new path is measured separately.
