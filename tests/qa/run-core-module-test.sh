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
(cd "$root/main" && GOWORK=off go mod download -json github.com/Zubrium/core/v3) > "$scratch/module.json"
python3 - "$scratch" "$mode" <<'PYTHON'
import json, os, runpy, shutil, sys
from pathlib import Path
scratch = Path(sys.argv[1])
source = Path(json.loads((scratch / "module.json").read_text())["Dir"])
core = scratch / "core"
shutil.copytree(source, core, copy_function=shutil.copyfile)
for directory, _, _ in os.walk(core):
    os.chmod(directory, 0o700)
# Use the pinned test runner's mapping for both mirrored tests and
# package-private probes. Production packages never compile these files.
mapping, _ = runpy.run_path(str(core / "tests/run.py"))["sources"]()
# go tool cover opens non-test source paths directly. Materialize probes
# only inside this private module copy. Keep test files in the Go overlay.
probes = {}
if sys.argv[2] == "coverage":
    for target, source in list(mapping.items()):
        if target.endswith("_test.go"):
            continue
        if not Path(source).is_relative_to(core / "tests/testsupport/overlay"):
            raise SystemExit("unexpected Core coverage source")
        with Path(target).open("xb") as output:
            output.write(Path(source).read_bytes())
        probes[str(Path(target).relative_to(core))] = str(Path(source).relative_to(core))
        del mapping[target]
    (scratch / "probes.json").write_text(json.dumps(probes))
if not mapping:
    raise SystemExit("pinned Core has no centralized test sources")
(scratch / "overlay.json").write_text(json.dumps({"Replace": mapping}))
PYTHON
cd "$scratch/core"
export GOWORK=off
case "$mode" in
  unit|lint|e2e) python3 tests/run.py "$mode" "$@" ;;
  vet)
    packages=$(go list ./... | grep -v "^github.com/Zubrium/core/v3/tests/")
    go vet -overlay="$scratch/overlay.json" -tags=core_test_sources $packages
    ;;
  build) go build ./... ;;
  coverage)
    [ "$#" -eq 1 ] || { echo "coverage requires an output path" >&2; exit 64; }
    # List packages without the test-source tag so mirrored sources are excluded.
    packages=$(go list ./...)
    go test -overlay="$scratch/overlay.json" -tags=core_test_sources -count=1 \
      -covermode=atomic -coverpkg=github.com/Zubrium/core/v3/... -coverprofile="$1" $packages
    # Report probe counters against the published test sources so the
    # caller can resolve all paths after scratch cleanup.
    python3 - "$scratch/probes.json" "$1" <<'PYTHON'
import json, sys
from pathlib import Path
probes = json.loads(Path(sys.argv[1]).read_text())
profile = Path(sys.argv[2])
prefix = "github.com/Zubrium/core/v3/"
lines = profile.read_text().splitlines(keepends=True)
for i, line in enumerate(lines):
    target, _, counters = line.removeprefix(prefix).partition(":")
    if target in probes:
        lines[i] = prefix + probes[target] + ":" + counters
profile.write_text("".join(lines))
PYTHON
    ;;
  test) go test -overlay="$scratch/overlay.json" -tags=core_test_sources "$@" ;;
esac
