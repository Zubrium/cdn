#!/usr/bin/env sh
# Test the pinned Core in a disposable copy. Go cannot overlay GOMODCACHE.
set -eu
[ "$#" -gt 0 ] || { echo "usage: $0 {unit|lint|e2e|vet|build|coverage|test} [arguments]" >&2; exit 64; }
mode=$1
shift
case "$mode" in unit|lint|e2e|vet|build|coverage|test) ;; *) echo "unknown mode: $mode" >&2; exit 64 ;; esac
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
scratch=$(mktemp -d "${TMPDIR:-/tmp}/zubrium-core-test.XXXXXX")
scratch=$(CDPATH= cd -- "$scratch" && pwd -P)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
(cd "$root/main" && GOWORK=off go mod download -json github.com/Zubrium/core/v2) > "$scratch/module.json"
python3 - "$scratch" <<'PYTHON'
import json, os, shutil, sys
from pathlib import Path
scratch = Path(sys.argv[1])
source = Path(json.loads((scratch / "module.json").read_text())["Dir"])
core = scratch / "core"
shutil.copytree(source, core, copy_function=shutil.copyfile)
for directory, _, _ in os.walk(core):
    os.chmod(directory, 0o700)
mapping = {}
for suite in ("unit", "e2e"):
    base = core / "tests" / suite
    for test in base.rglob("*_test.go"):
        target = core / test.relative_to(base)
        if target.exists() or str(target) in mapping:
            raise SystemExit(f"duplicate Core test target: {target}")
        mapping[str(target)] = str(test)
if not mapping:
    raise SystemExit("pinned Core has no centralized test sources")
(scratch / "overlay.json").write_text(json.dumps({"Replace": mapping}))
PYTHON
cd "$scratch/core"
export GOWORK=off
case "$mode" in
  unit|lint|e2e) python3 tests/run.py "$mode" "$@" ;;
  vet)
    packages=$(go list ./... | grep -v "^github.com/Zubrium/core/v2/tests/")
    go vet -overlay="$scratch/overlay.json" -tags=core_test_sources $packages
    ;;
  build) go build ./... ;;
  coverage)
    [ "$#" -eq 1 ] || { echo "coverage requires an output path" >&2; exit 64; }
    # List packages without the test-source tag so mirrored sources are excluded.
    packages=$(go list ./...)
    go test -overlay="$scratch/overlay.json" -tags=core_test_sources -count=1 \
      -covermode=atomic -coverpkg=github.com/Zubrium/core/v2/... -coverprofile="$1" $packages
    ;;
  test) go test -overlay="$scratch/overlay.json" -tags=core_test_sources "$@" ;;
esac
