#!/usr/bin/env bash
# acceptance-scenario: E2E-FEATURE-PROVIDER-001
set -euo pipefail

if [[ "${E2E_DISPOSABLE:-}" != "1" ]]; then
  echo "feature-provider browser acceptance requires the verified disposable Compose target" >&2
  exit 2
fi

: "${E2E_HARNESS_DIR:?run-scoped E2E harness directory is required}"
: "${E2E_FEATURE_PROVIDER_LIGHTHOUSE_OUTPUT_FILE:?sanitized Lighthouse evidence path is required}"

cd "$E2E_HARNESS_DIR"
./node_modules/.bin/playwright test \
  specs/feature-providers.spec.ts \
  --config playwright.config.ts \
  --reporter=list

echo "E2E-FEATURE-PROVIDER-001 PASS: two provider-backed pages and Lighthouse on both routes"
