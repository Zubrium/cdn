# Headless PostgreSQL promotion: dde66ee

| Check | Result |
| --- | --- |
| [GitHub Actions 53302002419](https://github.com/Zubrium/cdn/actions/runs/53302002419) | PASS |
| Checkout | `dde66eedea9cfd47a189a91adcb653f81217b566` |
| Command | `python3 tests/qa/run-headless-primary-promotion.py` |
| Acknowledged replay | 1/1 |
| Recovery | 2356 ms |
| Requests during fault | 48 successful, 168 failed; 2 replay retries |
| Cleanup | Containers, network and run root absent; ports available |

The hosted Linux controller fenced the run-owned primary after WAL replay and
promoted the standby. The application used a trusted test discovery adapter.
This is a controlled single-host test, not evidence of physical MultiZone
placement or automatic infrastructure fencing. Failed requests during the fault
are not counted as successful requests. The run manifest and bounded logs are
in the linked workflow artifact.
