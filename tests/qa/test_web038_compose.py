import unittest
from types import SimpleNamespace
from tests.qa.web038_compose import run_web038


class Web038GuardTests(unittest.TestCase):
    def test_invalid_run_rejected_before_docker(self):
        with self.assertRaisesRegex(ValueError, "run identity"):
            run_web038(SimpleNamespace(run_id="production"), {}, None)

    def test_invalid_fixture_rejected_before_docker(self):
        with self.assertRaisesRegex(ValueError, "fixture identity"):
            run_web038(SimpleNamespace(run_id="r255-compose-123-1"),
                       {"routes": [{"id": "invalid"}], "snapshotID": "invalid"}, None)

    def test_foreign_project_rejected_before_docker(self):
        with self.assertRaisesRegex(ValueError, "Compose identity"):
            run_web038(SimpleNamespace(run_id="r255-compose-123-1", project="production", context="default"),
                       {"routes": [{"id": "11111111-1111-4111-8111-111111111111"}],
                        "snapshotID": "22222222-2222-4222-8222-222222222222"}, None)


if __name__ == "__main__":
    unittest.main()
