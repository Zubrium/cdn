#!/usr/bin/env sh
# Run the Core cache listener reconnect acceptance against one explicitly
# configured run-scoped disposable PostgreSQL database.
set -eu

if [ "$#" -ne 0 ]; then
	printf '%s\n' "usage: $0" >&2
	exit 64
fi

: "${TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL:?provide a fresh disposable Core PostgreSQL DSN}"
: "${TMPDIR:?TMPDIR must be set for temporary acceptance overlays}"

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
ledger="$script_dir/core-cache-scenarios.json"
checker="$script_dir/scenario-ledger.py"
work_dir=$(mktemp -d "$TMPDIR/core-cache-integration.XXXXXX") || exit $?
trap 'rm -rf "$work_dir"' EXIT HUP INT TERM
overlay="$work_dir/overlay.json"
log="$work_dir/cache-invalidation-reconnect.log"

python3 "$checker" "$ledger" || exit $?
python3 "$root/tests/go-overlay.py" > "$overlay" || exit $?

printf '%s\n' "==> running Core cache integration scenario: TestDisposableCacheInvalidationReconnect/CACHE-015"
if ! (cd "$root/main" && "$script_dir/run-core-module-test.sh" test -count=1 -v \
	-run '^TestDisposableCacheInvalidationReconnect$/^CACHE-015$' github.com/Zubrium/core/infrastructure/postgres) > "$log" 2>&1; then
	cat "$log" >&2
	exit 1
fi
cat "$log"
if ! grep -qF -- "--- PASS: TestDisposableCacheInvalidationReconnect/CACHE-015" "$log"; then
	printf '%s\n' "Core cache integration selector produced no CACHE-015 pass result; refusing a zero-test success" >&2
	exit 1
fi
