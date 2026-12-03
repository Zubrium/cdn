# Website Build Recovery Implementation Plan

> **For agentic workers:** Implement inline in the current checkout; no subagents.

**Goal:** Automatically resume durable Website build records that were committed before Coordinator accepted their workflow, without a repeated HTTP request.

**Architecture:** Website scans its own scoped `website/builds` records during final activation, after Core has activated Coordinator. It reuses only the immutable stored plan and stable `build/<id>` idempotency key. A missing, non-ready, or mismatched snapshot marks the build failed; storage/workflow outages abort activation and preserve queued state for retry.

**Tech Stack:** Go, Website application service, Core-scoped RecordDataStore, Coordinator WorkflowClient, existing acceptance ledger.

**Spec:** `spec/engines/website/SPEC-static-site-artifact.md`, `docs/WEBSITE-BUILD-WORKFLOW.md`.

## Global Constraints

- Core remains the only persistence owner; Website accesses records through its scoped capability.
- Durable workflows remain in Core Coordinator; no new public endpoint or operation is added.
- Startup recovery does not rebuild or re-resolve mutable inputs; it replays the persisted immutable plan.
- CAS and stable idempotency keys protect concurrent recovery and lost acknowledgements.
- Cancellation, page limits, and configured storage limits remain authoritative; no hidden retry count or scan cap is added.

## Review Focus

- A crash after the queued-record commit but before the first Coordinator start must resume on startup.
- A lost Coordinator acknowledgement or concurrent replay must not create duplicate workflows.
- Invalid, deleted, non-ready, or revision-mismatched snapshots must fail closed without starting work.
- A temporary Core/Coordinator error must leave the record recoverable and prevent false readiness.
- Pagination must examine every queued record and terminate on malformed/non-advancing cursors.

### Task 1: Application recovery and lifecycle wiring

**Files:** `engines/website/application/build_recovery.go`, `engines/website/application/build_workflow.go`, `main/internal/composition/components.go`, `main/internal/composition/website_component.go`, `tests/go/engines/website/application/website_build_workflow_test.go`, `tests/go/main/internal/composition/profile_full_test.go`, `tests/qa/website-scenarios.json`, `spec/engines/website/SPEC-static-site-artifact.md`, `docs/WEBSITE-BUILD-WORKFLOW.md`, `docs/TODO-admin-snapshots-content-files.md`, `tests/ACCEPTANCE-MATRIX.md`, `docs/QA_REPORT.md`.

- [x] Add failing application acceptance coverage for interrupted start, stable payload/idempotency, invalid snapshot, pagination, cancellation and transient Coordinator outage; add full-profile capability dependency coverage.
- [x] Run targeted Website and composition tests and confirm they fail before the recovery API and profile predicate exist.
- [x] Implement paginated `Service.RecoverQueuedBuilds(ctx)` and invoke it from Website final activation only when the full build capability is registered.
- [x] Run Website tests/acceptance/vet/build and full-profile main tests/vet/build; update the artifact spec, active TODO, acceptance matrix and QA evidence.

### Task 2: Disposable production restart acceptance

- [ ] Run WEB-038 against an isolated full-profile PostgreSQL/S3 setup, verify both pre-Start recovery and lost-ack restart, inventory exact resources, and clean only resources created by that run. Current preflight found the Docker Desktop and OrbStack sockets unavailable; no test services or data were touched.
