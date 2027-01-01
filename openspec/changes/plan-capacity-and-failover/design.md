## Context

The checked-in CDN candidate pins Core `3a18190352cb`; the Core capacity
and recovery evidence covers other commits and synthetic operations. The
isolated Core `fe517c7` CDN preflight passed builds and unit tests after a
pinned-connection budget change. It did not run product load or browser E2E.
The `CDN` Core load profile is not the deployed CDN.

## Test environment

Use a disposable CDN deployment built from an exact CDN commit and immutable
Core pin, on the same verified 1/2/4/8-shard infrastructure used for Core.
Record image/build digests, configuration with secrets removed, schema version,
resource identities and limits, routing maps, generator topology and time.
Use private databases, buckets, volumes, ports, credentials and run IDs.
The operator owns proxy policy. No production service or participant data is used.

## Workload and diagnosis

Freeze a versioned product mix before testing. Include path-only public Router
artifact reads, authenticated Admin API reads and writes, Content publication,
Website snapshot/prerender activation, Loader uploads and idempotent replay,
Forms submissions and background recovery. Use synthetic data, realistic payload
sizes and distinct hot-key and uniform variants. Separate HTTP requests,
background workflows and completed business journeys. Record the mix, cache
warmth, object sizes, concurrency and offered/successful rates per operation.

Correlate HTTP ingress, process-local bus, worker queue, Coordinator and Core
SQL/storage timings with bounded trace IDs. Record CPU, memory, I/O, pool waits,
queue age and rejections. Compare the product run with the Core-only baseline
on the same resources. Investigate measured bottlenecks before tuning; preserve
ACL, CSRF, CAS, durability, idempotency and scoped stream boundaries.

## Acceptance and failure handling

Run normal load separately from fault injection. Target 600 successful HTTP
requests/s for 15 minutes and 480/s for 2 hours for the frozen product mix.
These product targets are independent of Core Balanced operations. Use p95
≤ 100 ms, p99 ≤ 250 ms and ≤ 0.1% unexpected errors for the normal HTTP mix,
with per-operation results and separate workflow completion deadlines agreed
before the run. Report offered versus completed requests and retries.

In separate runs stop one disposable shard and fence/promote a synchronized
primary. Verify independent routes, permissions, complete-list behavior,
acknowledged Content/Forms/Loader results, immutable artifacts, Router CAS,
workflow recovery and idempotent replay. Record RTO, RPO, backlog and the
predeclared recovery objectives. A successful retry must not hide an error.
Use browser checks for representative journeys and Admin accessibility after
recovery. No browser write may target a shared or production deployment.

## Release gate

Keep Core-only and CDN results distinct. Document passed, failed, skipped and
unavailable scenarios with denominators and evidence for the exact pins.
A development pseudo-version does not close the immutable Core RC gate.
Only after independent Core acceptance and CDN product acceptance may the
stable release be declared. Retain the failing stages and verify cleanup of
only resources created by the run.
