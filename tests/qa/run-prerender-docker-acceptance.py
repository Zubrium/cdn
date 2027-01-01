#!/usr/bin/env python3
"""Run the real Prerender Docker worker through the run-scoped mTLS executor."""

from __future__ import annotations

import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile


ROOT = Path(__file__).resolve().parents[2]
STAGING_DIRECTORY = Path("/var/lib/zubrium/prerender")


def main() -> int:
    image = os.environ.get("WEBSITE_QA_PRERENDER_IMAGE", "")
    staging = Path(os.environ.get("TMPDIR", ""))
    required = (
        "WEBSITE_TEST_SANDBOX_DOCKER_BINARY",
        "WEBSITE_TEST_SANDBOX_DOCKER_HOST",
        "WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE",
        "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE",
        "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE",
    )
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", image):
        raise SystemExit("Prerender worker acceptance requires the exact immutable image ID")
    if staging != STAGING_DIRECTORY or not staging.is_dir() or staging.is_symlink():
        raise SystemExit("Prerender worker acceptance requires the run-scoped shared staging directory")
    if any(not os.environ.get(key) for key in required):
        raise SystemExit("Prerender worker acceptance requires all run-scoped mTLS executor settings")
    if not (ROOT / "go.work").is_file() or not (ROOT / "tests/go-overlay.py").is_file():
        raise SystemExit("Prerender worker acceptance is not running from the mounted checkout")

    with tempfile.NamedTemporaryFile(
        mode="w", prefix="prerender-worker-overlay-", suffix=".json", dir=staging
    ) as overlay:
        generate = subprocess.run(
            ["python3", str(ROOT / "tests/go-overlay.py")], cwd=ROOT, stdout=overlay, check=False
        )
        if generate.returncode != 0:
            return generate.returncode
        overlay.flush()
        command = [
            "go",
            "test",
            "-count=1",
            "-v",
            "-overlay=" + overlay.name,
            "-run",
            "^TestDockerWorkerPublishesPinnedLifecycleArtifact$",
            ".",
        ]
        result = subprocess.run(command, cwd=ROOT / "workers/prerender", check=False)
    if result.returncode == 0:
        print(
            "scenario=PRERENDER-WORKER-LIFECYCLE result=PASS denominator=1/1 "
            "runtime=real-prerender-worker executor=run-scoped-mTLS"
        )
    return result.returncode


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except OSError as error:
        print(f"Prerender worker acceptance setup failed: {error}", file=sys.stderr)
        raise SystemExit(1) from error
