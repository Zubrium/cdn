## Context

The current candidate pins Core `v3.0.0-rc.6` and Crico `v0.1.2`.
Core acceptance runs in the Core repository; CDN measures the product
independently. An RC pin and successful smoke do not close the release gate.
Evidence is valid only for the recorded revisions and workload.

## Test environment

Use a disposable CDN deployment built from an exact CDN commit and immutable Core pin. Record image/build digests, configuration with secrets removed, schema version, resource identities and limits, routing maps, generator topology and time. Use private databases, buckets, volumes, ports, credentials and run IDs. No production service or participant data is used. Physical placement and shared budgets must be labelled.

## Workload and diagnosis

The headless HTTP mix is 50% public, 20% HCL configuration, 10%
Content/Website, 10% Forms, 5% uploads and 5% other HCL reads. HCL uses
mTLS; uploads contain a 68-byte PNG. Background workflows are measured
separately. Freeze payloads and operation distributions for each run. Include
uniform and hot-key variants, synthetic data and idempotent replay. Record
cache warmth, object sizes, concurrency and offered/successful rates per
operation.

Correlate HTTP ingress, process-local bus, worker queue, Coordinator and Core SQL/storage timings with bounded trace IDs. Record CPU, memory, I/O, pool waits, queue age and rejections. Compare the product run with the Core-only baseline on the same resources. Preserve ACL, CSRF, CAS, durability, idempotency and scoped stream boundaries.

## Acceptance and failure handling

Measure product capacity independently. Core's 600/480 targets do not apply to CDN. Run 60-second uninstrumented calibration stages at explicit rates before selecting the 15-minute peak and 2-hour endurance rates. Record each selected rate in the manifest. Declare product rates from calibration and report the sustainable envelope for each deployment. Normal HTTP SLO is p95 <= 100 ms, p99 <= 250 ms and <= 0.1% unexpected errors. Declare separate upload and workflow deadlines before the run. For the 68-byte synchronous upload, use p95 <= 1000 ms and p99 <= 2000 ms; file staging and commit are included. Workflow completion is measured separately. Previous calibrations that applied the normal HTTP threshold remain failures under their original gate. Report offered versus completed requests and retries.

In separate runs stop one disposable shard and fence/promote a synchronized primary. Verify independent routes, permissions, complete-list behavior, acknowledged Content/Forms/Loader results, immutable artifacts, Router CAS, workflow recovery and idempotent replay. Record RTO, RPO, backlog and recovery objectives. A successful retry must not hide an error. Use browser checks for representative journeys and HCL access after recovery. No browser write may target a shared or production deployment.

## Release gate

Keep Core-only and CDN results distinct. Document passed, failed, skipped and unavailable scenarios with denominators and evidence for exact pins. A development pseudo-version does not close the immutable Core RC gate. Only after independent Core acceptance and CDN product acceptance may the stable release be declared. Retain failing stages and verify cleanup of only resources created by the run.
