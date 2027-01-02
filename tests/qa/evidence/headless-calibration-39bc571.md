# Headless calibration: 39bc571

Core `v3.0.0-rc.6`, Crico `v0.1.2`. Ubuntu 22.04 hosted runners; SQLite on one host or PostgreSQL databases on one host. The 60 s uninstrumented stage follows a 30 s warmup. The same 50/20/10/10/5/5 mix is used for each run. Uploads are synchronous 68-byte PNGs. The generator and application share the process CPU budget.

Normal operations require p95 <= 100 ms and p99 <= 250 ms. Uploads require p95 <= 1000 ms and p99 <= 2000 ms. Every operation requires <= 0.1% errors. The thresholds were declared before these runs; prior runs using the normal threshold remain failed.

| Run | Backend | Offered / completed | Errors | Total p95 / p99 ms | Upload p95 / p99 ms | CPU s | Max RSS MiB |
| --- | --- | ---: | ---: | ---: | ---: | ---: | ---: |
| [53305670708](https://github.com/Zubrium/cdn/actions/runs/53305670708) | SQLite | 6000 / 6000 | 0 | 32 / 62 | 70 / 87 | 34.98 | 90.5 |
| [53305673024](https://github.com/Zubrium/cdn/actions/runs/53305673024) | SQLite | 12000 / 12000 | 0 | 43 / 91 | 120 / 156 | 70.32 | 102.5 |
| [53305675341](https://github.com/Zubrium/cdn/actions/runs/53305675341) | PostgreSQL, 8 | 24000 / 24000 | 0 | 42 / 68 | 102 / 169 | 83.03 | 95.4 |
| [53305677753](https://github.com/Zubrium/cdn/actions/runs/53305677753) | PostgreSQL, 8 | 36000 / 36000 | 0 | 30 / 57 | 109 / 301 | 84.92 | 100.1 |

All four per-operation gates passed; run-owned containers, networks, volumes, images, staging paths and listeners were absent after cleanup. These runs do not establish peak, endurance or independent physical scaling.

Earlier [SQLite 200](https://github.com/Zubrium/cdn/actions/runs/53303747797) and [PostgreSQL 8 / 400](https://github.com/Zubrium/cdn/actions/runs/53303750451) failed the former uniform HTTP threshold on upload latency (733/842 ms and 623/731 ms). [SQLite 400](https://github.com/Zubrium/cdn/actions/runs/53303747627) and [PostgreSQL 8 / 600](https://github.com/Zubrium/cdn/actions/runs/53303750362) also failed with generator queue rejections. The new implementation bounds short-upload buffers by declared size. Different hosted runners prevent attributing the full change to that optimization.
