# Headless build restart at c23d1df

Core `v3.0.0-rc.6`, Crico `v0.1.2`. Command:
`python3 tests/qa/run-headless-configuration.py` on a GitHub-hosted
disposable Compose stack. [Run 53294172087](https://github.com/Zubrium/cdn/actions/runs/53294172087).

| Input | Expected | Result |
| --- | --- | --- |
| Lose the Coordinator Start acknowledgement after its commit, then close and restart Core/CDN | Startup recovers the queued build with the original workflow and root task; repeating the request returns the same build and it reaches ready with an artifact | PASS 1/1 |
| HCL publication and public route | Published page and Forms operate; private paths remain isolated | PASS 1/1; public isolation 4/4 |
| Run-owned resources | No remaining containers, network, volumes, images, staging, listeners or Docker context | PASS |

The test checks the durable workflow identity before the client retry, so the
retry cannot mask a missing startup recovery. This is a graceful runtime
restart with injected acknowledgement loss, not an abrupt process crash.
It does not establish the complete historical WEB-038 browser scenario.
