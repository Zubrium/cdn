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


if __name__ == "__main__":
    unittest.main()
