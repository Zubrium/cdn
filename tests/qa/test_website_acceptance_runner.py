#!/usr/bin/env python3
"""Regression tests for the Website acceptance runner environment."""

from __future__ import annotations

import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
SCRIPT = ROOT / "tests/qa/run-website-red.sh"


class WebsiteAcceptanceRunnerTests(unittest.TestCase):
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
                "import json, os, sys\n"
                "with open(os.environ['GO_CALLS'], 'a', encoding='utf-8') as calls:\n"
                "    calls.write(json.dumps({'cache': os.environ.get('GOCACHE'), 'args': sys.argv[1:]}) + '\\n')\n"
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

    def test_integration_builds_only_the_scenario_owner_package(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            temp_root = Path(tmp)
            bin_dir = temp_root / "bin"
            bin_dir.mkdir()
            docker_config = (temp_root / "docker config").resolve()
            docker_config.mkdir()
            (docker_config / "config.json").write_text('{"auths":{}}', encoding="utf-8")
            docker_wrapper = docker_config / "context-wrapper"
            docker_wrapper.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            docker_wrapper.chmod(0o700)
            sandbox_tls = docker_config / "sandbox-tls"
            sandbox_tls.mkdir(mode=0o700)
            for name in ("ca.pem", "client.pem", "client-key.pem"):
                path = sandbox_tls / name
                path.write_text("test material", encoding="utf-8")
                path.chmod(0o600)
            calls_path = temp_root / "go-calls.jsonl"
            python_shim = bin_dir / "python3"
            python_shim.write_text(
                f"#!{os.sys.executable}\n"
                "import sys\n"
                "args = sys.argv[1:]\n"
                "if args and args[0] == '-':\n"
                "    sys.argv = args\n"
                "    exec(compile(sys.stdin.read(), '<stdin>', 'exec'))\n"
                "elif '--test-groups' in args:\n"
                "    print('\\n'.join([\n"
                "        'tests/go/main/cmd/zubrium/website_media_derivative_acceptance_test.go|TestWebsiteMediaDerivativeAcceptance|TestWebsiteMediaDerivativeAcceptance/WEB-019',\n"
                "        'tests/go/main/cmd/zubrium/website_page_retirement_acceptance_test.go|TestWebsitePageRetirementAcceptance|TestWebsitePageRetirementAcceptance/WEB-022',\n"
                "        'tests/go/main/cmd/zubrium/website_prerender_acceptance_test.go|TestWebsitePrerenderAcceptance|TestWebsitePrerenderAcceptance/WEB-020,TestWebsitePrerenderAcceptance/WEB-020/WORKER-PRERENDER-001,TestWebsitePrerenderAcceptance/WEB-020/WEB-032,TestWebsitePrerenderAcceptance/WEB-020/WEB-032/WORKER-PRERENDER-002,TestWebsitePrerenderAcceptance/WEB-020/WEB-032/WORKER-PRERENDER-002/WORKER-PRERENDER-003',\n"
                "        'tests/go/main/cmd/zubrium/website_publication_fanout_acceptance_test.go|TestWebsitePublicationFanoutAcceptance|TestWebsitePublicationFanoutAcceptance/WEB-021',\n"
                "    ]))\n"
                "elif args and args[0].endswith('go-overlay.py'):\n"
                "    print('{}')\n",
                encoding="utf-8",
            )
            python_shim.chmod(0o755)
            go_shim = bin_dir / "go"
            go_shim.write_text(
                f"#!{os.sys.executable}\n"
                "import json, os, sys\n"
                "args = sys.argv[1:]\n"
                "with open(os.environ['GO_CALLS'], 'a', encoding='utf-8') as calls:\n"
                "    calls.write(json.dumps({'args': args}) + '\\n')\n"
                "pattern = args[args.index('-run') + 1] if '-run' in args else ''\n"
                "test_name = pattern.removeprefix('^').removesuffix('$')\n"
                "if test_name == 'TestWebsiteScenarioLedger':\n"
                "    print('--- PASS: TestWebsiteScenarioLedger (0.00s)')\n"
                "else:\n"
                "    matches = {\n"
                "        'TestWebsiteMediaDerivativeAcceptance': ['TestWebsiteMediaDerivativeAcceptance/WEB-019', 'TestWebsiteMediaDerivativeAcceptance/WEB-019/WORKER-MEDIA-001', 'TestWebsiteMediaDerivativeAcceptance/WEB-019/WORKER-MEDIA-002', 'TestWebsiteMediaDerivativeAcceptance/WEB-019/WORKER-MEDIA-003'],\n"
                "        'TestWebsitePageRetirementAcceptance': ['TestWebsitePageRetirementAcceptance/WEB-022'],\n"
                "        'TestWebsitePrerenderAcceptance': ['TestWebsitePrerenderAcceptance/WEB-020', 'TestWebsitePrerenderAcceptance/WEB-020/WORKER-PRERENDER-001', 'TestWebsitePrerenderAcceptance/WEB-020/WEB-032', 'TestWebsitePrerenderAcceptance/WEB-020/WEB-032/WORKER-PRERENDER-002', 'TestWebsitePrerenderAcceptance/WEB-020/WEB-032/WORKER-PRERENDER-002/WORKER-PRERENDER-003'],\n"
                "        'TestWebsitePublicationFanoutAcceptance': ['TestWebsitePublicationFanoutAcceptance/WEB-021'],\n"
                "    }\n"
                "    for name in matches[test_name]: print(f'--- PASS: {name} (0.00s)')\n"
                "print('PASS')\n",
                encoding="utf-8",
            )
            go_shim.chmod(0o755)

            env = os.environ.copy()
            env.update(
                {
                    "GO_CALLS": str(calls_path),
                    "PATH": f"{bin_dir}{os.pathsep}{env['PATH']}",
                    "TMPDIR": str(temp_root),
                    "WEBSITE_TEST_DISPOSABLE": "1",
                    "WEBSITE_TEST_RUN_ID": "runner-test",
                    "WEBSITE_TEST_POSTGRES_DSN": "postgres://qa:qa@127.0.0.1:55433/qa?sslmode=disable",
                    "WEBSITE_TEST_POSTGRES_MIGRATION_DSN": "postgres://qa:qa@127.0.0.1:55433/qa?sslmode=disable",
                    "WEBSITE_TEST_S3_BUCKET": "qa-test-bucket",
                    "WEBSITE_TEST_S3_MOCK": "1",
                    "WEBSITE_QA_PRERENDER_IMAGE": "sha256:" + "0" * 64,
                    "WEBSITE_TEST_MEDIA_IMAGE": "sha256:" + "1" * 64,
                    "DOCKER_CONFIG": str(docker_config),
                    "WEBSITE_TEST_DOCKER_BINARY": str(docker_wrapper),
                    "WEBSITE_TEST_SANDBOX_DOCKER_BINARY": shutil.which("docker") or "/usr/bin/docker",
                    "WEBSITE_TEST_SANDBOX_DOCKER_HOST": "tcp://executor.example.invalid:2376",
                    "WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE": str(sandbox_tls / "ca.pem"),
                    "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE": str(sandbox_tls / "client.pem"),
                    "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE": str(sandbox_tls / "client-key.pem"),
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
            integration_calls = [
                call["args"]
                for call in calls
                if "-run" in call["args"]
                and call["args"][call["args"].index("-run") + 1] != "^TestWebsiteScenarioLedger$"
            ]
            self.assertEqual(len(integration_calls), 4)
            self.assertEqual([args[-1] for args in integration_calls], ["./cmd/zubrium"] * 4)

            missing_media = env.copy()
            missing_media.pop("WEBSITE_TEST_MEDIA_IMAGE")
            result = subprocess.run(
                ["sh", str(SCRIPT), "integration"],
                cwd=ROOT,
                env=missing_media,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertNotEqual(result.returncode, 0)
            self.assertIn("WEBSITE_TEST_MEDIA_IMAGE", result.stderr)
            after_missing_media = [
                json.loads(line)
                for line in calls_path.read_text(encoding="utf-8").splitlines()
            ]
            self.assertEqual(len(after_missing_media), len(calls) + 1)
            self.assertEqual(
                after_missing_media[-1]["args"][after_missing_media[-1]["args"].index("-run") + 1],
                "^TestWebsiteScenarioLedger$",
            )


if __name__ == "__main__":
    unittest.main()
