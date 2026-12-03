#!/usr/bin/env python3
"""Regression tests for the concurrency acceptance runner environment."""

from __future__ import annotations

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "tests/qa/run-concurrency-admission-red.sh"


class ConcurrencyAcceptanceRunnerTests(unittest.TestCase):
    def test_explicit_go_cache_is_used_for_scenario_builds(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            temp_root = Path(tmp)
            bin_dir = temp_root / "bin"
            bin_dir.mkdir()
            calls_path = temp_root / "go-calls.jsonl"
            requested_cache = temp_root / "shared-go-cache"
            go_shim = bin_dir / "go"
            go_shim.write_text(
                "#!/usr/bin/env python3\n"
                "import json, os, re, sys\n"
                "args = sys.argv[1:]\n"
                "selector = args[args.index('-run') + 1]\n"
                "match = re.search(r'^\\^([^$]+)\\$/\\^([^$]+)\\$', selector)\n"
                "if not match: raise SystemExit('unexpected -run selector: ' + selector)\n"
                "test_name, scenario_id = match.groups()\n"
                "with open(os.environ['GO_CALLS'], 'a', encoding='utf-8') as calls:\n"
                "    calls.write(json.dumps({'cache': os.environ.get('GOCACHE'), 'args': args}) + '\\n')\n"
                "print(f'--- PASS: {test_name}/{scenario_id} (0.00s)')\n"
                "print('PASS')\n",
                encoding="utf-8",
            )
            go_shim.chmod(0o755)

            env = os.environ.copy()
            env.update(
                {
                    "GO_CALLS": str(calls_path),
                    "GOCACHE": str(requested_cache),
                    "PATH": f"{bin_dir}{os.pathsep}{env['PATH']}",
                    "TMPDIR": str(temp_root),
                }
            )
            result = subprocess.run(
                ["sh", str(SCRIPT), "unit"],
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
