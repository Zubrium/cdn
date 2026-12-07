# Page Templates Implementation Plan

> **For agentic workers:** Implement the checked tasks in this plan in the current checkout. User authorization to execute is already supplied.

**Goal:** Complete the Website page-template workflow with independent typed custom fields, page-level editing, and opt-in per-page CAS bulk application.

**Architecture:** Keep template records in Website's system-scoped Core record namespace and snapshots as the only page-structure persistence. Store custom-field schema and values in snapshot metadata, copy them into template configuration, and materialize an independent copy per page. Reuse the existing single-page template-application endpoint for each target in a bulk run, recording each CAS outcome independently.

**Tech Stack:** Go Website application and shared contracts, OpenAPI 3.1, React 18/TypeScript Admin, Vitest, Go tests.

**Spec:** `spec/engines/website/SPEC-website-engine.md`; `spec/engines/website/SPEC-site-editor-workspace.md`.

## Global Constraints

- Core remains the only persistence gateway; Website owns its records and page snapshot policy.
- Route topology, public URLs, system Content values, publications, media bytes, and runtime behavior do not enter templates.
- Existing template and snapshot versioned records remain readable through explicit versioned upcasting.
- Existing single-page template application keeps its exact template revision, parent snapshot revision, confirmation, and idempotency contract.
- Custom fields use only text, textarea, number, boolean, select, and URL; they have no implicit SEO/runtime behavior.
- No destructive QA or writes to the running QA stack are required for these code/unit checks.

## Review Focus

- Invalid field schema/value pairs, duplicate keys/options, unknown value keys, invalid URLs, and required empty values are rejected server-side.
- v1 stored templates are explicitly upcast to the new template schema without rewriting the existing record.
- Custom-field schema/value copies are independent when a template creates or applies to a page.
- Bulk preview excludes non-ready pages; a concurrent change on one page produces one failed CAS result while later page operations still run.
- A changed/deleted template after preview is reported per operation, with no silent refresh or partial preview acceptance.

---

### Task 1: Versioned typed custom-field contract

**Files:** `pkg/contracts/website_admin.go`, `engines/website/presentation/contract.go`, `engines/website/application/pages_templates.go`, `engines/website/application/create_snapshot.go`, new Website application tests.

- [x] Add field, option, and schema/value DTOs and bump page-template configuration to version 2.
- [x] Write RED tests for canonical valid values, invalid field/value types, and old v1 template upcasting.
- [x] Implement strict validation, v1→v2 stored-record upcasting, digest verification, snapshot metadata validation, and page materialization.
- [x] Verify each new test passes and prior Website application tests remain green.

### Task 2: Contract/spec/acceptance synchronization

**Files:** `spec/engines/website/SPEC-website-engine.md`, `spec/engines/website/SPEC-site-editor-workspace.md`, `spec/presentation/openapi/website.yaml`, `tests/ACCEPTANCE-MATRIX.md`.

- [x] Specify typed fields, per-page copy semantics, exact field types/validation, and no SEO/runtime effect.
- [x] Specify opt-in bulk preview and individual CAS/idempotency outcomes through the existing endpoint.
- [x] Add independent input/result acceptance scenarios and denominator.

### Task 3: Admin template and page field editing

**Files:** `frontend/admin/src/types.ts`, `frontend/admin/src/api.ts`, `frontend/admin/src/pages/site/PageTemplatesPage.tsx`, `frontend/admin/src/pages/site/PageDetailPage.tsx`, shared custom-field editor/helpers and tests.

- [x] Add RED tests for blank configuration, copied page fields, and page/template field form behavior.
- [x] Add typed schema/value editor controls with validation and independent snapshots.
- [x] Keep SEO at the individual page; remove the top Website-editor Settings item while keeping site-wide metadata reachable from the Settings area.
- [x] Verify loading, empty, read-only, save/error, cancellation, and unsaved-state behavior.

### Task 4: Opt-in bulk apply preview and result report

**Files:** `frontend/admin/src/pages/site/PageTemplatesPage.tsx`, a focused template-batch helper, tests.

- [x] Add RED tests proving preview is read-only, CAS inputs are fixed before confirmation, and one conflict does not stop later targets.
- [x] Add explicit multiple-page selection, per-page before/after diff, one confirmation, sequential independent applications, and per-page success/error results.
- [x] Correct selection/orphan messaging and disallow retired or non-ready targets.

### Task 5: Evidence and task status

**Files:** `docs/TODO-admin-snapshots-content-files.md`, `tests/ACCEPTANCE-MATRIX.md`, `docs/QA_REPORT.md`.

- [x] Run focused Website Go and Admin tests, then required module/frontend checks feasible within the available disk budget.
- [x] Record exact commands, outcomes, and denominators; leave environment-limited scenarios open.
- [x] Mark only scenarios supported by fresh evidence as passed.

**Result:** focused template follow-up 3/3 PASS. `engines/website` checks, Admin
typecheck/test/build/ESLint, Website unit+contract selectors, and OpenAPI
structure/operation/Go-contract checks passed. Browser apply is isolated to an
in-memory mock API; see `tests/qa/evidence/20261207-page-templates-v2.md` for
the exact limitation and observed outcomes.
