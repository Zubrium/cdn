# CDN headless product peak, 2027-01-02

[GitHub Actions run 53287188019](https://github.com/Zubrium/cdn/actions/runs/53287188019)
used the disposable Compose environment and the HCL configuration path at
commit `297992d` (see the run for its exact checkout SHA). The workload used
SQLite/FS, a published page, and durable Forms sessions and submissions.
The run failed its product load gate.

| Metric | Observed |
| --- | ---: |
| Offered | 540,000 |
| Scheduled | 517,637 |
| Successful RPS | 430.98 |
| Errors including unscheduled and dependent submissions | 151,948 (28.14%) |
| p50 / p95 / p99 | 197 / 531 / 750 ms |
| Elapsed | 900.39 s |
| Process CPU | 1,770.21 s |
| Heap / maximum RSS | 28,748,176 / 143,372,288 bytes |

| Operation | Offered | Errors | p95 / p99 |
| --- | ---: | ---: | ---: |
| Page | 378,000 | 15,913 | 563 / 772 ms |
| Session | 81,000 | 61,739 | 429 / 658 ms |
| Submit | 81,000 | 74,296 | 354 / 682 ms |

Gate: 600 RPS for 900 s, success at least 95% of target, errors at most
0.1%, p95 at most 100 ms and p99 at most 250 ms. CPU includes the in-process
load generator. The original run did not classify HTTP, transport and
scheduler failures; the aggregate does not establish a root cause.
The run artifact records cleanup PASS, no remaining project containers,
networks, volumes, images, staging directory or listeners.
