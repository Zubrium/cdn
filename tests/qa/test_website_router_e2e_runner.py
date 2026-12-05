import re
from pathlib import Path
import unittest


RUNNER = Path(__file__).with_name("run-website-router-e2e.sh")


class WebsiteRouterE2ERunnerTests(unittest.TestCase):
    def test_forwards_pinned_media_image_to_disposable_stack(self):
        source = RUNNER.read_text(encoding="utf-8")
        match = re.search(
            r'(?s)WEBSITE_TEST_RUN_ID="\$run_id".*?tests/qa/docker/up\.sh',
            source,
        )
        self.assertIsNotNone(match, "E2E runner must invoke the disposable stack")
        self.assertRegex(
            match.group(0),
            r'WEBSITE_TEST_MEDIA_IMAGE="\$WEBSITE_QA_MEDIA_IMAGE"\s*\\\s*',
            "the digest-pinned E2E media image must reach docker/up.sh",
        )

    def test_forwards_mtls_executor_and_generates_one_shared_config(self):
        source = RUNNER.read_text(encoding="utf-8")
        match = re.search(
            r'(?s)WEBSITE_TEST_RUN_ID="\$run_id".*?tests/qa/docker/up\.sh',
            source,
        )
        self.assertIsNotNone(match, "E2E runner must invoke the disposable stack")
        for name in (
            "WEBSITE_QA_SANDBOX_DOCKER_HOST",
            "WEBSITE_QA_SANDBOX_DOCKER_CA_FILE",
            "WEBSITE_QA_SANDBOX_DOCKER_CLIENT_CERT_FILE",
            "WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE",
        ):
            self.assertIn(name, match.group(0), f"E2E runner must forward {name}")
        self.assertIn('"sandbox_executor:"', source)
        self.assertIn('"  docker_host: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_HOST"])', source)
        self.assertNotRegex(source, r'"  docker_binary: " \+ yaml\(docker_bin\)')


if __name__ == "__main__":
    unittest.main()
