# Design Token Runtime E2E Implementation Plan

> **Execution:** Continue inline in the active Website Engine task. Higher-priority workspace policy disables subagents.

**Goal:** Prove that a v2 snapshot theme and its pinned feature tokens produce browser-visible responsive CSS, load a registered WOFF2 font, and expose the logo only through the assigned path-based Router artifact.

**Architecture:** Extend the disposable full-profile E2E feature fixture with declared design tokens and a small semantic render probe. The fixture creates an immutable themed child snapshot before the final profile starts. Trusted publication bindings pin that snapshot to two configured Router route IDs; the real durable publication workflow builds each route/locale, packages the verified prerender manifest into Router's static artifact contract, and activates it with CAS. The browser scenario verifies route-specific artifacts, public CSS, computed styles, font loading, logo delivery, and sibling-route isolation.

**Tech Stack:** Go E2E shim, TypeScript, Playwright, Admin/Website/Router HTTP contracts, disposable PostgreSQL/S3 harness.

**Spec:** `spec/engines/website/SPEC-design-tokens.md`; `tests/ACCEPTANCE-MATRIX.md` DESIGN-008.

## Global Constraints

- Snapshot design uses `DesignSystem.formatVersion=2`; saving creates a child snapshot and leaves the parent immutable.
- Builds select an existing Router route ID; callers do not submit or override the canonical path.
- The scenario exercises publication build → verified artifact packaging → Router CAS; it does not assign a raw worker manifest directly to Router.
- Router matches paths only; all test resources are created inside a fresh disposable run and are removed only by that run's cleanup.
- Feature CSS uses `--feature-<featureKey>-<key>`; registered fonts use verified WOFF2 bytes and artifact-relative URLs.
- Do not add product runtime fallbacks, external dependencies, or persistent user data.

## Review Focus

- Runtime CSS can point at the wrong route path: assert route CSS/font URLs succeed and sibling route URLs return 404.
- Breakpoint overrides can compile in the wrong order or fail to apply: assert computed size below and above the 768px threshold.
- Font files can be present in a manifest yet fail browser decoding: assert the WOFF2 response MIME and a loaded `FontFace` from `document.fonts`.
- The logo can leak a Core file ID or omit the trusted feature context: assert the rendered image URL is path-scoped, loads, and contains no Core ID in markup.
- Snapshot API acceptance can differ from the editor's saved theme: reread the child theme and verify parent immutability before publication.

## File Structure

- `tests/e2e/setup.mjs`: add declared tokens and render probes to the disposable real feature ZIP.
- `tests/e2e/helpers/files.ts`: provide a valid original WOFF2 fixture upload helper.
- `tests/e2e/specs/design-system.spec.ts`: implement DESIGN-008 browser and public Router acceptance.
- `tests/e2e/e2e_shim_test.go`: register the exact Playwright scenario.
- `tests/qa/run-website-router-e2e.sh`: include DESIGN-008 in the unfiltered expected scenario list.
- `tests/qa/e2e-scenarios.json`, `tests/ACCEPTANCE-MATRIX.md`, `docs/TODO-admin-snapshots-content-files.md`, `docs/QA_REPORT.md`: record input/result, denominator, and fresh evidence after the run.

---

### Task 1: Write DESIGN-008 acceptance first

**Interfaces:** `tests/e2e/specs/design-system.spec.ts` exports the browser scenario as `DESIGN-008`; the Go shim selects that exact title.

- [x] Write `DESIGN-008` in `tests/e2e/specs/design-system.spec.ts` with assertions for immutable parent/child, separate route/locale artifacts, 390/800px computed size, loaded font, logo, and sibling 404.
- [x] Register it in `tests/e2e/e2e_shim_test.go`, the default E2E scenario list, and `tests/qa/e2e-scenarios.json`.
- [x] Run the isolated scenario against the real publication fixture and verify that the durable workflow packages the worker manifest and CAS-activates the Router artifact.

### Task 2: Extend the disposable feature fixture and close any product gap

**Interfaces:** The imported feature remains `e2e-page@1.0.0` and declares `heading-size`, `heading-font`, and `accent` design tokens. Its semantic heading reads those CSS properties; the logo is rendered from `context.systemAssets.logoUrl`.

**Input:** A child snapshot theme with a registered WOFF2 font, a logo, a 20px base heading size, a 32px override at 768px, and a feature token linked to the base font token; trusted bindings configure two routes for each locale.

**Expected result:** The publication workflow produces a distinct packaged Router artifact per route and locale using the canonical route path; CSS and WOFF2 return successfully; computed heading size is 20px at 390px and 32px at 800px; the custom font is loaded; logo bytes load through `systemAssets.logoUrl`; the unthemed sibling route cannot read themed assets; parent design data is unchanged.

- [x] Add WOFF2 fixture helper and upload a valid font with an explicit `font/woff2` content type.
- [x] Declare the three feature tokens and CSS rules in the existing ZIP fixture; preserve current publication, hydration, media, and sibling-placement behavior.
- [x] Run the isolated scenario again; fix only the owning layer if the acceptance test exposes a product defect.
- [x] Run existing design-system and media E2E scenarios to ensure the changed fixture preserves their contracts.

### Task 3: Register, execute, and reconcile evidence

- [x] Register the scenario in the Go shim and default E2E runner; add its independent input/result row to `tests/qa/e2e-scenarios.json` and update the agreed denominator.
- [x] Run the filtered scenario and the full E2E suite with `tests/qa/run-website-router-e2e.sh` on fresh run IDs and record the exact resource inventory before cleanup.
- [x] Verify the run-scoped PostgreSQL, MinIO bucket, ports, and temporary paths are removed while its evidence logs remain.
- [x] Update DESIGN-008, the acceptance ledger, active TODO, and QA report after fresh pass; rerun ledger validation and `git diff --check`.

**Historical full-profile evidence (r81; not current-checkout acceptance):** Run `codex-mvp-r81` passed all 16 Playwright scenarios plus Loader restart and caching-proxy acceptance. `DESIGN-008`, `E2E-MEDIA-001`, `E2E-ROUTER-PATH-005`, locale, retirement, route cleanup, Loader resume, and CACHE-009 passed at that time. Current-checkout E2E scenarios are `not_run` in r115. Resource inventory and cleanup verification are in `output/e2e/codex-mvp-r81/resources.txt` and `cleanup-verification.log`; browser output is `output/e2e/codex-mvp-r81/playwright.log`.
