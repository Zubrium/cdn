#!/usr/bin/env python3
"""Map centralized Go tests and test-support sources onto package paths."""
import json
import os
import sys
from pathlib import Path

script_path = Path(sys.argv[0])
if not script_path.is_absolute():
    logical_pwd = os.environ.get("PWD")
    base = Path.cwd()
    if logical_pwd and Path(logical_pwd).resolve() == base.resolve():
        base = Path(logical_pwd)
    script_path = base / script_path
root = Path(os.path.abspath(script_path)).parent.parent
tests = root / "tests" / "go"
mapping = {}
core_dir = os.environ.get("WEBSITE_CORE_QA_DIR")
if core_dir and not Path(core_dir).is_absolute():
    raise SystemExit("WEBSITE_CORE_QA_DIR must be an absolute path")
for source in sorted(tests.rglob("*.go")):
    relative = source.relative_to(tests)
    is_test = source.name.endswith("_test.go")
    is_support = "testsupport" in relative.parts
    if not is_test and not is_support:
        continue
    if relative.parts[0] == "core":
        if not core_dir:
            continue
        target = Path(core_dir).joinpath(*relative.parts[1:])
    else:
        target = root / relative
    if target.exists():
        raise SystemExit(f"Refusing to overlay an existing file: {target}")
    if is_test and not target.parent.is_dir():
        raise SystemExit(f"Go package directory does not exist: {target.parent}")
    if is_support:
        # Go's vet tool resolves the package directory before applying the
        # overlay, so the overlaid test-support directory must exist on disk.
        target.parent.mkdir(parents=True, exist_ok=True)
    mapping[str(target)] = str(source)
if not mapping:
    raise SystemExit("No Go tests found")
json.dump({"Replace": mapping}, sys.stdout, sort_keys=True)
