# Observability — status

Headless CDN observability normalization was profiled and optimized.
[Benchmark and race evidence](../tests/qa/evidence/observability-key-normalization.md).
Product load acceptance remains open; see [diagnostics](../tests/qa/evidence/headless-product-diagnostics.md).

## Historical status

OBS contract: [SPEC-observability](../openspec/specs/observability/spec.md). The disposable Collector/OpenObserve integration passed its gate and scenarios `OBS-001..OBS-010` (10/10): [report](../output/e2e/mvp-20261204-r227-obs/obs-integration-report.json), [cleanup](../output/e2e/mvp-20261204-r227-obs/cleanup-verification.txt). Admin notification SSE passed UI-POL-013 (5/5 subchecks) in r229+r230.

## Active work

No active observability or deployment acceptance blockers remain. The full-profile Compose deployment gate passed 1/1 in r259 on a fresh Ubuntu 22.04 runner. It verified the full product profile, isolated PostgreSQL/Moto/Collector/OpenObserve resources, mTLS sandbox executor, staging permissions, health/readiness, one public Router listener, browser route smoke and exact-run cleanup: [status](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/status.txt), [preflight](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/preflight-manifest.txt), [cleanup](../output/e2e/r259-compose-47542283641-1/r255-compose-47542283641-1/cleanup-verification.txt).

`OBS-001..010`, UI-POL-013 and `DEPLOY-COMPOSE-001` have separate denominators and evidence. The deployment gate is not included in the OBS scenario count. Current aggregate status and limitations are in [QA report](QA_REPORT.md) and [acceptance matrix](../tests/ACCEPTANCE-MATRIX.md).
