#!/usr/bin/env python3
"""Regression tests for the Core acceptance runner environment."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "tests/qa/run-core-red.sh"


class CoreAcceptanceRunnerTests(unittest.TestCase):
    def test_explicit_go_cache_is_used_for_integration_build(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            temp_root = Path(tmp)
            bin_dir = temp_root / "bin"
            bin_dir.mkdir()
            calls_path = temp_root / "go-calls.jsonl"
            requested_cache = temp_root / "shared-go-cache"
            core_dir = temp_root / "core-module"
            test_file = core_dir / "tests/e2e/infrastructure/postgres/coordinator_task_result_integration_test.go"
            test_file.parent.mkdir(parents=True)
            test_file.write_text('func TestDisposableOwnerScopedTaskResult(t *testing.T) { t.Run("CORE-001", nil) }', encoding="utf-8")
            runner = core_dir / "tests/run.py"
            runner.parent.mkdir(parents=True, exist_ok=True)
            runner.write_text(
                "from pathlib import Path\n"
                "def sources():\n"
                "    root = Path(__file__).resolve().parents[1]\n"
                "    return ({str(root / 'probe_test.go'): str(root / 'source_test.go')}, {})\n"
            )
            go_shim = bin_dir / "go"
            go_shim.write_text(
                "#!/usr/bin/env python3\n"
                "import json, os, sys\n"
                "with open(os.environ['GO_CALLS'], 'a', encoding='utf-8') as calls:\n"
                "    calls.write(json.dumps({'cache': os.environ.get('GOCACHE'), 'args': sys.argv[1:]}) + '\\n')\n"
                "if sys.argv[1:3] == ['mod', 'download']:\n"
                "    print(json.dumps({'Dir': os.environ['FAKE_CORE_DIR']}))\n"
                "    sys.exit(0)\n"
                "print('--- PASS: TestDisposableOwnerScopedTaskResult/CORE-001 (0.00s)')\n"
                "print('PASS')\n",
                encoding="utf-8",
            )
            go_shim.chmod(0o755)

            env = os.environ.copy()
            env.update(
                {
                    "GO_CALLS": str(calls_path),
                    "FAKE_CORE_DIR": str(core_dir),
                    "GOCACHE": str(requested_cache),
                    "PATH": f"{bin_dir}{os.pathsep}{env['PATH']}",
                    "TMPDIR": str(temp_root),
                    "TEST_CORE_OWNER_TASK_RESULT_DATABASE_URL": (
                        "postgres://postgres@127.0.0.1:50997/"
                        "zubrium_core_qa_core_task_r74?sslmode=disable"
                    ),
                }
            )
            result = subprocess.run(
                ["sh", str(SCRIPT), "integration"],
                cwd=ROOT,
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            calls = [json.loads(line) for line in calls_path.read_text(encoding="utf-8").splitlines()]
            self.assertTrue(calls, "the acceptance runner did not invoke Go")
            self.assertEqual({call["cache"] for call in calls}, {str(requested_cache)})


if __name__ == "__main__":
    unittest.main()
