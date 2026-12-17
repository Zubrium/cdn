#!/usr/bin/env python3
"""Regression tests for logical workspace paths in Go overlay mappings."""

from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path
import unittest


SCRIPT = Path(__file__).parents[1] / "go-overlay.py"


class GoOverlayPathTests(unittest.TestCase):
    def test_preserves_logical_tmp_workspace_path(self) -> None:
        with tempfile.TemporaryDirectory(dir="/tmp") as temporary_directory:
            logical_root = Path(temporary_directory)
            physical_root = logical_root.resolve()
            (physical_root / "core/example").mkdir(parents=True)
            source = physical_root / "tests/go/core/example/scenarios_test.go"
            source.parent.mkdir(parents=True)
            source.write_text("package example\n", encoding="utf-8")
            script = physical_root / "tests/go-overlay.py"
            script.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(SCRIPT, script)

            result = subprocess.run(
                [sys.executable, str(logical_root / "tests/go-overlay.py")],
                cwd=logical_root,
                capture_output=True,
                text=True,
                check=False,
                env={**os.environ, "WEBSITE_CORE_QA_DIR": str(logical_root / "core")},
            )

        self.assertEqual(result.returncode, 0, result.stderr)
        mapping = json.loads(result.stdout)["Replace"]
        expected_target = str(logical_root / "core/example/scenarios_test.go")
        self.assertIn(expected_target, mapping)


if __name__ == "__main__":
    unittest.main()
