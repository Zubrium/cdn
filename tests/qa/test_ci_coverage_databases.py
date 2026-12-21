import runpy
import unittest
from pathlib import Path
from urllib.parse import urlsplit


coverage_databases = runpy.run_path(str(Path(__file__).with_name("run-ci-coverage.py")))["coverage_databases"]


class CoverageDatabaseTests(unittest.TestCase):
    def test_isolates_databases_and_preserves_shared_roles(self):
        env = {
            "TEST_CORE_DATABASE_URL": "postgres://qa:secret@localhost:5432/zubrium_core_qa_api_ci?sslmode=disable",
            "TEST_CORE_PLATFORM_DATABASE_URL": "postgres://runtime:other@localhost:5432/zubrium_core_qa_platform_ci?sslmode=disable",
            "TEST_CORE_PLATFORM_MIGRATION_DATABASE_URL": "postgres://qa:secret@localhost:5432/zubrium_core_qa_platform_ci?sslmode=disable",
            "TEST_COORDINATOR_DATABASE_URL": "postgres://qa:secret@localhost:5432/zubrium_core_qa_coordinator_ci?sslmode=disable",
            "TEST_SESSION_MODES_DATABASE_URL": "postgres://qa:secret@localhost:5432/zubrium_core_qa_sessions_ci?sslmode=disable",
            "TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL": "postgres://qa:secret@localhost:5432/zubrium_core_qa_cache_ci?sslmode=disable",
            "UNRELATED": "unchanged",
        }
        result, databases = coverage_databases(env)
        self.assertEqual(len(databases), 5)
        for key in env.keys() - {"UNRELATED"}:
            before, after = urlsplit(env[key]), urlsplit(result[key])
            self.assertEqual(before.netloc, after.netloc)
            self.assertEqual(before.query, after.query)
            self.assertTrue(after.path.endswith("_coverage_ci"))
        self.assertEqual(result["UNRELATED"], "unchanged")
        self.assertEqual(urlsplit(result["TEST_CORE_PLATFORM_DATABASE_URL"]).path,
                         urlsplit(result["TEST_CORE_PLATFORM_MIGRATION_DATABASE_URL"]).path)

    def test_rejects_non_ci_targets(self):
        for url in ("postgres://qa:secret@production:5432/zubrium_core_qa_api_ci",
                    "postgres://qa:secret@localhost:5432/customer",
                    "postgres://qa:secret@localhost:5433/zubrium_core_qa_api_ci"):
            with self.subTest(url=url), self.assertRaises(ValueError):
                coverage_databases({"TEST_CORE_DATABASE_URL": url})


if __name__ == "__main__":
    unittest.main()
