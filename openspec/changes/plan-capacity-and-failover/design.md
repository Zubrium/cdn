## Context

The development candidate pins Core `726b5eadee0c` by immutable Go pseudo-version. It includes SQL execution optimizations and workflow notification isolation and targeted wakeup for committed child operations. Core smoke, peak and endurance acceptance are tracked separately in the Core repository. This development pin does not close the RC or product release gates. Prior evidence applies only to its recorded revisions. Synthetic Core operations do not establish CDN product capacity.

## Test environment

Use a disposable CDN deployment built from an exact CDN commit and immutable Core pin. Record image/build digests, configuration with secrets removed, schema version, resource identities and limits, routing maps, generator topology and time. Use private databases, buckets, volumes, ports, credentials and run IDs. No production service or participant data is used. Physical placement and shared budgets must be labelled.

## Workload and diagnosis

The approved HTTP mix is 50% public reads, 20% Admin reads, 10% Content/Website, 10% Forms, 5% uploads and 5% other APIs. Measure background workflows separately. Freeze payload sizes and operation distributions before each run. Include uniform and hot-key variants, synthetic data, realistic payloads and idempotent replay. Record cache warmth, object sizes, concurrency and offered/successful rates per operation.

Correlate HTTP ingress, process-local bus, worker queue, Coordinator and Core SQL/storage timings with bounded trace IDs. Record CPU, memory, I/O, pool waits, queue age and rejections. Compare the product run with the Core-only baseline on the same resources. Preserve ACL, CSRF, CAS, durability, idempotency and scoped stream boundaries.

## Acceptance and failure handling

Measure product capacity independently. Core's 600/480 targets do not apply to CDN. Declare product rates from calibration and report the sustainable envelope for each deployment. Normal HTTP SLO is p95 <= 100 ms, p99 <= 250 ms and <= 0.1% unexpected errors. Declare separate upload and workflow deadlines before the run. Report offered versus completed requests and retries.

In separate runs stop one disposable shard and fence/promote a synchronized primary. Verify independent routes, permissions, complete-list behavior, acknowledged Content/Forms/Loader results, immutable artifacts, Router CAS, workflow recovery and idempotent replay. Record RTO, RPO, backlog and recovery objectives. A successful retry must not hide an error. Use browser checks for representative journeys and Admin accessibility after recovery. No browser write may target a shared or production deployment.

## Release gate

Keep Core-only and CDN results distinct. Document passed, failed, skipped and unavailable scenarios with denominators and evidence for exact pins. A development pseudo-version does not close the immutable Core RC gate. Only after independent Core acceptance and CDN product acceptance may the stable release be declared. Retain failing stages and verify cleanup of only resources created by the run.
