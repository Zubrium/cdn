#!/usr/bin/env python3
"""Run acceptance tests against a writable copy of the pinned Core module."""
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile


def main():
    if len(sys.argv) < 3 or sys.argv[1] != "--":
        raise SystemExit("usage: with-core-workspace.py -- command [arguments...]")
    root = Path(__file__).resolve().parents[2]
    env = os.environ.copy()
    env.update(GOWORK="off", GO111MODULE="on")
    result = subprocess.run(
        ["go", "mod", "download", "-json", "github.com/Zubrium/core"],
        cwd=root / "main", env=env, check=True, capture_output=True, text=True,
    )
    module = json.loads(result.stdout)
    if "Error" in module or not module.get("Dir"):
        raise SystemExit("Cannot download the pinned Core module")
    with tempfile.TemporaryDirectory(prefix="website-core-qa-") as directory:
        temporary = Path(directory)
        core = temporary / "core"
        shutil.copytree(module["Dir"], core)
        for path in [core, *core.rglob("*")]:
            path.chmod(path.stat().st_mode | 0o200)
        # Preserve the product workspace and its local replacements. The
        # temporary Core copy receives the package-level acceptance overlays.
        workspace = (root / "go.work").read_text()
        workspace = re.sub(
            r"\./[A-Za-z0-9_./-]+",
            lambda match: json.dumps(str(root / match.group()[2:]), ensure_ascii=False),
            workspace,
        )
        workspace += "\nuse " + json.dumps(str(core), ensure_ascii=False) + "\n"
        work = temporary / "go.work"
        work.write_text(workspace)
        sums = root / "go.work.sum"
        if sums.exists():
            shutil.copyfile(sums, temporary / "go.work.sum")
        env = os.environ.copy()
        env.update(
            GOWORK=str(work),
            WEBSITE_CORE_QA_DIR=str(core),
            WEBSITE_REPOSITORY_ROOT=str(root),
        )
        return subprocess.run(sys.argv[2:], env=env).returncode


if __name__ == "__main__":
    sys.exit(main())
