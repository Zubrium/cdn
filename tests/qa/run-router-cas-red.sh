#!/usr/bin/env sh
# Run Router CAS-recovery unit and disposable integration acceptance.
set -eu

usage() {
	printf '%s\n' "usage: $0 {unit|integration|all}" >&2
}

[ "$#" -eq 1 ] || { usage; exit 64; }
selector=$1
case "$selector" in
	unit|integration|all) ;;
	*) usage; exit 64 ;;
esac

: "${TMPDIR:?TMPDIR must be set for temporary acceptance overlays}"
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
ledger="$script_dir/router-cas-scenarios.json"
checker="$script_dir/scenario-ledger.py"
work_dir=$(mktemp -d "$TMPDIR/router-cas-acceptance.XXXXXX")
cleanup_work_dir() {
	python3 - "$work_dir" <<'PY'
import pathlib
import shutil
import sys
shutil.rmtree(pathlib.Path(sys.argv[1]), ignore_errors=True)
PY
}
trap cleanup_work_dir EXIT HUP INT TERM
overlay="$work_dir/overlay.json"

python3 "$checker" "$ledger"
python3 "$root/tests/go-overlay.py" > "$overlay"

run_unit() {
	log="$work_dir/router-cas-unit.log"
	if ! (cd "$root/engines/router" && go test -race -count=1 -v -overlay="$overlay" \
		-run '^TestReplaceLocaleTargetRecoversCommittedCASAfterLostAcknowledgement$' ./features/routes/repository) > "$log" 2>&1; then
		cat "$log" >&2
		return 1
	fi
	if ! grep -q -- '^--- PASS: TestReplaceLocaleTargetRecoversCommittedCASAfterLostAcknowledgement (' "$log"; then
		cat "$log" >&2
		printf '%s\n' "Router CAS lost-ack regression did not run" >&2
		return 1
	fi
	cat "$log"
}

require_integration_env() {
	missing=""
	for name in WEBSITE_TEST_DISPOSABLE WEBSITE_TEST_RUN_ID WEBSITE_TEST_POSTGRES_DSN WEBSITE_TEST_POSTGRES_MIGRATION_DSN WEBSITE_TEST_S3_BUCKET; do
		eval "value=\${$name-}"
		[ -n "$value" ] || missing="$missing $name"
	done
	if [ "${WEBSITE_TEST_S3_MOCK:-}" != "1" ]; then
		for name in WEBSITE_TEST_S3_ENDPOINT WEBSITE_TEST_S3_ACCESS_KEY WEBSITE_TEST_S3_SECRET_KEY; do
			eval "value=\${$name-}"
			[ -n "$value" ] || missing="$missing $name"
		done
	fi
	[ -z "$missing" ] || { printf '%s\n' "missing disposable integration variables:$missing" >&2; return 1; }
	[ "$WEBSITE_TEST_DISPOSABLE" = "1" ] || { printf '%s\n' "WEBSITE_TEST_DISPOSABLE must equal 1" >&2; return 1; }
	case "$WEBSITE_TEST_RUN_ID" in
		*[!A-Za-z0-9._-]*|'') printf '%s\n' "WEBSITE_TEST_RUN_ID must be run-specific" >&2; return 1 ;;
	esac
}

run_integration() {
	require_integration_env
	log="$work_dir/router-cas-integration.log"
	if ! (cd "$root/main" && go test -count=1 -v -tags=website_acceptance -overlay="$overlay" \
		-run '^TestRouterCASAcceptance$' ./cmd/zubrium) > "$log" 2>&1; then
		cat "$log" >&2
		return 1
	fi
	if ! grep -Eq -- '^[[:space:]]*--- PASS: TestRouterCASAcceptance/ROUTER-CAS-001 \(' "$log"; then
		cat "$log" >&2
		printf '%s\n' "ROUTER-CAS-001 did not produce an exact PASS marker" >&2
		return 1
	fi
	cat "$log"
}

case "$selector" in
	unit) run_unit ;;
	integration) run_integration ;;
	all) run_unit; run_integration ;;
esac
