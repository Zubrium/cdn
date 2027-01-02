# Headless product diagnostics

| Run | Offered | Successful RPS | Errors | p95 / p99 | CPU seconds |
| --- | ---: | ---: | ---: | ---: | ---: |
| [53290134526](https://github.com/Zubrium/cdn/actions/runs/53290134526) | 18000 | 446.25 | 4549 | 479 / 675 ms | 59.3 |
| [53291119090](https://github.com/Zubrium/cdn/actions/runs/53291119090) | 18000 | 599.14 | 24 | 8 / 20 ms | 46.42 |
| [53291550251](https://github.com/Zubrium/cdn/actions/runs/53291550251) | 18000 | 598.82 | 32 | 8 / 11 ms | 44.89 |
| [53292434740](https://github.com/Zubrium/cdn/actions/runs/53292434740) | 18000 | 599.85 | 4 | 5 / 15 ms | 36.21 |

All offered 600 requests/s for 30 s. CPU includes the in-process generator.
The first run included queue deadlines; later runs had Forms HTTP 503 and
dependent submissions. The last two exceeded the 0.1% error budget despite
meeting the latency target. No Core resource rejection was recorded in the
last two. Cleanup passed. These are shared-runner diagnostics, not release
capacity evidence. CPU profiling identified repeated normalizer construction;
[the optimization](observability-key-normalization.md) is measured separately.
The last run used the optimized checkout; its 4 errors (0.022%) were within
the 0.1% diagnostic budget. It is not a 15 minute or endurance acceptance.
