#!/usr/bin/env sh
# Run the local Router path-only unit scenarios using the centralized test overlay.
set -eu

if [ "$#" -gt 0 ]; then
	printf '%s\n' "usage: $0" >&2
	exit 64
fi
: "${TMPDIR:?TMPDIR must be set for temporary acceptance overlays}"

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
ledger="$script_dir/router-path-scenarios.json"
checker="$script_dir/scenario-ledger.py"
work_dir=$(mktemp -d "$TMPDIR/router-path-acceptance.XXXXXX")
trap 'rm -rf "$work_dir"' EXIT HUP INT TERM
overlay="$work_dir/overlay.json"
targets="$work_dir/unit-targets"

python3 "$checker" "$ledger"
python3 "$root/tests/go-overlay.py" > "$overlay"
python3 "$checker" --test-targets unit "$ledger" > "$targets"
if [ ! -s "$targets" ]; then
	printf '%s\n' "no Router path-only unit scenarios are registered" >&2
	exit 1
fi

while IFS='|' read -r test_file test_symbol; do
	[ -n "$test_file" ] && [ -n "$test_symbol" ] || continue
	case "$test_file" in
		tests/go/presentation/router/*) module="presentation/router" ;;
		tests/go/engines/router/*) module="engines/router" ;;
		*) printf '%s\n' "unsupported Router path test file: $test_file" >&2; exit 1 ;;
	esac
	case "$test_symbol" in
		*/*) ;;
		*) printf '%s\n' "$test_symbol must include its exact scenario subtest" >&2; exit 1 ;;
	esac
	top_level=${test_symbol%%/*}
	log="$work_dir/$(printf '%s' "$test_symbol" | tr '/|' '__').log"
	printf '%s\n' "==> running $test_symbol in $module with race detector"
	if ! (cd "$root/$module" && go test -race -count=1 -v -overlay="$overlay" -run "^${top_level}$" ./...) > "$log" 2>&1; then
		cat "$log" >&2
		exit 1
	fi
	if ! grep -q -- "--- PASS: $test_symbol" "$log"; then
		cat "$log" >&2
		printf '%s\n' "$test_symbol did not produce a PASS result" >&2
		exit 1
	fi
	cat "$log"
done < "$targets"
