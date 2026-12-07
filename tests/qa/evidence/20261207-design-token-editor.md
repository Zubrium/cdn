# Admin design editor: feature-owned tokens

Checkout: branch `dev_v2`, HEAD `cc3e10e`, working tree. The working tree also contains separate in-progress page-template changes; those files were not edited by this design-token change. User-owned `.claude/` and `.idea/LanguageServersSettings.xml` were left untouched.

## Change under verification

- The Design tab lists and edits values declared by pinned feature manifests. It no longer offers site-owned groups/tokens or links between feature and base tokens.
- A feature can declare distinct tokens for light and dark styling; the Admin editor presents those declarations as ordinary independent fields and does not impose a global theme mode.
- Opening a legacy v2 design prepares an editable child draft: linked values become literals at effective responsive widths, stale keys and empty breakpoints are dropped, and the original snapshot is not mutated.
- Fonts, logo, feature-value comparison, and responsive overrides for declared feature tokens remain available.
- OpenAPI and design-token specification describe the retained legacy wire fields and the current editor behavior.

## Results

| Check | Result |
| --- | --- |
| `pnpm exec vitest run --config vite.config.ts ../../tests/frontend/admin/src/domains/design-system/types.test.ts ../../tests/frontend/admin/src/domains/design-system/parent-comparison.test.ts` from `frontend/admin/` | PASS, 7/7 tests in 2 files. Includes legacy link materialization, responsive values, source immutability, and value-based parent comparison. |
| `node ../../tests/run-admin-tests.mjs` from `frontend/admin/` | PASS, 325/325 tests in 70 files. |
| ESLint for the four changed Admin design-system files, `--max-warnings=0` | PASS. |
| `../../frontend/node_modules/.bin/tsc --noEmit -p tsconfig.json` from `tests/e2e/` | PASS; refreshed browser spec type-checks. |
| `git diff --check` | PASS. |
| `pnpm --filter @website-engine/admin typecheck` from `frontend/` | BLOCKED by unrelated current `PageTemplatesPage.tsx` errors at lines 386–399 (`ApplicationPreview`/`PageTemplateApplicationOutcome` result typing). No design-system files were reported. |
| Live browser E2E | NOT RUN. The changed `E2E-DESIGN-001` requires a disposable Admin/API target with a pinned color-token fixture. |

No database, bucket, volume, running stack, or user data was used or changed by these checks.
