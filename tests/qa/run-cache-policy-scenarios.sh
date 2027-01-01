#!/usr/bin/env sh
# CDN-owned configuration policy only. Core cache behavior is tested in Core.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/cdn-cache-policy.XXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
python3 "$root/tests/qa/scenario-ledger.py" "$root/tests/qa/cache-policy-scenarios.json"
python3 "$root/tests/go-overlay.py" > "$tmp/overlay.json"
(cd "$root/main" && go test -count=1 -v -overlay="$tmp/overlay.json" -run '^TestWarmupSourceScenarios$/^CACHE-013$' ./internal/config) > "$tmp/result" 2>&1 || { cat "$tmp/result"; exit 1; }
cat "$tmp/result"
grep -q -- '--- PASS: TestWarmupSourceScenarios/CACHE-013 ' "$tmp/result" || { echo "Missing scenario PASS" >&2; exit 1; }
