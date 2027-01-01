"""Guard the boundary between CDN checks and the independently tested Core."""
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[2]


class CoreOwnershipTests(unittest.TestCase):
    def test_active_runners_do_not_execute_core_suites(self):
        paths = [ROOT / "main/Makefile", ROOT / "tests/qa/gates.json"]
        paths += list((ROOT / ".github/workflows").glob("*.yml"))
        paths += list((ROOT / "tests/qa").glob("run-*.sh"))
        paths += list((ROOT / "tests/qa").glob("run-*.py"))
        forbidden = ("run-core-module-test", "run-core-red", "run-core-cache",
                     "run-coordinator-red", "run-ci-coverage", "tests/run.py",
                     "exercise_pinned_core_matrix", "core-matrix.txt")
        for path in paths:
            with self.subTest(path=path.relative_to(ROOT)):
                source = path.read_text(encoding="utf-8")
                for marker in forbidden:
                    self.assertNotIn(marker, source)


if __name__ == "__main__":
    unittest.main()
