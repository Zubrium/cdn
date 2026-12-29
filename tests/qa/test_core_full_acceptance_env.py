#!/usr/bin/env python3
"""Regression tests for private environment propagation in Core acceptance."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "tests/qa/run-core-acceptance.sh"


class CoreFullAcceptanceEnvironmentTests(unittest.TestCase):
    def test_private_env_values_reach_go_children_without_being_printed(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            temp_root = Path(tmp)
            env_file = temp_root / "private.env"
            env_file.write_text(
                "QA_ENV_PROBE=run-specific-value\n"
                "CORE_QA_S3_MOCK=1\n"
                "TEST_CORE_S3_ENDPOINT=http://127.0.0.1:50998\n"
                "TEST_CORE_PLATFORM_S3_ENDPOINT=http://127.0.0.1:50998\n",
                encoding="utf-8",
            )
            bin_dir = temp_root / "bin"
            bin_dir.mkdir()
            calls_path = temp_root / "go-calls.jsonl"
            core = temp_root / "core"
            (core / "tests/unit").mkdir(parents=True)
            (core / "tests/unit/example_test.go").write_text("package example\n")
            (core / "tests/run.py").write_text(
                "from pathlib import Path\n"
                "import subprocess, sys\n"
                "def sources():\n"
                "    root = Path(__file__).resolve().parents[1]\n"
                "    return ({str(root / 'probe_test.go'): str(root / 'source_test.go')}, {})\n"
                "if __name__ == '__main__':\n"
                "    subprocess.run(['go', sys.argv[1]], check=True)\n"
            )
            go_shim = bin_dir / "go"
            go_shim.write_text(
                "#!/usr/bin/env python3\n"
                "import json, os, sys\n"
                "with open(os.environ['GO_CALLS'], 'a', encoding='utf-8') as calls:\n"
                "    calls.write(json.dumps({'probe': os.environ.get('QA_ENV_PROBE'), 's3': os.environ.get('TEST_CORE_S3_ENDPOINT'), 'platform_s3': os.environ.get('TEST_CORE_PLATFORM_S3_ENDPOINT'), 'args': sys.argv[1:]}) + '\\n')\n"
                "if sys.argv[1:3] == ['mod', 'download']:\n"
                "    print(json.dumps({'Dir': os.environ['FAKE_CORE_DIR']}))\n"
                "if sys.argv[1:3] == ['list', './...']:\n"
                "    print('github.com/Zubrium/core/presentation')\n",
                encoding="utf-8",
            )
            go_shim.chmod(0o755)

            env = os.environ.copy()
            env.update(
                {
                    "GO_CALLS": str(calls_path),
                    "FAKE_CORE_DIR": str(core),
                    "PATH": f"{bin_dir}{os.pathsep}{env['PATH']}",
                    "QA_ENV_FILE": str(env_file),
                    "TMPDIR": str(temp_root),
                }
            )
            result = subprocess.run(
                ["sh", str(SCRIPT), "run"],
                cwd=ROOT,
                env=env,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertNotIn("run-specific-value", result.stdout + result.stderr)
            calls = [json.loads(line) for line in calls_path.read_text(encoding="utf-8").splitlines()]
            self.assertTrue({"unit", "lint", "e2e", "vet", "build"} <=
                            {call["args"][0] for call in calls})
            self.assertTrue(any(call["args"][0] == "vet" for call in calls))
            self.assertTrue(any(call["args"][0] == "build" for call in calls))
            self.assertEqual({call["probe"] for call in calls}, {"run-specific-value"})
            self.assertEqual({call["s3"] for call in calls}, {None})
            self.assertEqual({call["platform_s3"] for call in calls}, {None})


if __name__ == "__main__":
    unittest.main()
