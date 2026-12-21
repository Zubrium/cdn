"""Resolve the version pinned by main and execute its own test sources in a temporary copy."""
from functools import lru_cache
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[2]


@lru_cache(maxsize=1)
def source():
    manifest = (ROOT / "main/go.mod").read_text()
    match = re.search(r"(?m)^\s*github\.com/Zubrium/core\s+(v[0-9][^\s]*)\s*$", manifest)
    if not match:
        raise RuntimeError("Core must be pinned in main/go.mod")
    version = match[1]
    result = subprocess.run(
        ["go", "mod", "download", "-json", "github.com/Zubrium/core@" + version],
        cwd=ROOT / "main", env={**os.environ, "GOWORK": "off"},
        text=True, capture_output=True, check=True,
    )
    info = json.loads(result.stdout)
    if not info.get("Dir") or info.get("Version") != version:
        raise RuntimeError("Cannot resolve the pinned Core module")
    return "core@" + version, Path(info["Dir"])


def run(args):
    _, original = source()
    if not args or args[0] not in {"test", "vet", "build"}:
        raise SystemExit("usage: run-pinned-core.py {test|vet|build} [go arguments]")
    with tempfile.TemporaryDirectory(prefix="zubrium-pinned-core-") as directory:
        root = Path(directory).resolve() / "core"
        shutil.copytree(original, root, copy_function=shutil.copyfile)
        for parent, _, _ in os.walk(root):
            Path(parent).chmod(0o700)
        env = {**os.environ, "GOWORK": "off"}
        command, *flags = args
        flags = [flag for flag in flags if not flag.startswith("-overlay=")]
        if command in {"test", "vet"}:
            mapping = {}
            for suite in ("unit", "e2e"):
                base = root / "tests" / suite
                for file in base.rglob("*_test.go"):
                    target = root / file.relative_to(base)
                    if target.exists() or str(target) in mapping:
                        raise RuntimeError("Conflicting Core test overlay")
                    mapping[str(target)] = str(file)
            overlay = Path(directory) / "overlay.json"
            overlay.write_text(json.dumps({"Replace": mapping}))
            if "./..." in flags:
                packages = subprocess.check_output(
                    ["go", "list", "./..."], cwd=root, env=env, text=True
                ).splitlines()
                packages = [p for p in packages if not p.startswith("github.com/Zubrium/core/tests/")]
                flags = [f for f in flags if f != "./..."] + packages
            flags = [f"-overlay={overlay}", "-tags=core_test_sources", *flags]
        return subprocess.run(["go", command, *flags], cwd=root, env=env).returncode
