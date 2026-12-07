import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


RUNNER = Path(__file__).with_name("run-compose-acceptance.py")
SPEC = importlib.util.spec_from_file_location("compose_acceptance", RUNNER)
assert SPEC is not None and SPEC.loader is not None
COMPOSE_ACCEPTANCE = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(COMPOSE_ACCEPTANCE)


class ComposeAcceptanceHelperTests(unittest.TestCase):
    def test_build_identity_is_tied_to_the_run_and_checkout(self):
        identity = COMPOSE_ACCEPTANCE.compose_build_identity(
            "r255-compose-12345-1",
            "86e8fd892cfcc61a1803a02e657283e0bf04d711",
        )

        self.assertEqual(identity, "r255-compose-12345-1-86e8fd892cfc")

    def test_health_readiness_contract_requires_identity_only_on_healthz(self):
        COMPOSE_ACCEPTANCE.validate_health_readiness(
            204,
            "r255-compose-12345-1-86e8fd892cfc",
            204,
            "r255-compose-12345-1-86e8fd892cfc",
            "bootstrap",
        )

    def test_health_readiness_contract_rejects_status_and_health_identity_mismatches(self):
        expected = "r255-compose-12345-1-86e8fd892cfc"
        cases = (
            (503, expected, 204, "Admin health check"),
            (204, "different-build", 204, "build identity"),
            (204, expected, 503, "readiness check"),
        )

        for health_status, identity, ready_status, message in cases:
            with self.subTest(health_status=health_status, identity=identity, ready_status=ready_status):
                with self.assertRaisesRegex(COMPOSE_ACCEPTANCE.AcceptanceError, message):
                    COMPOSE_ACCEPTANCE.validate_health_readiness(
                        health_status, identity, ready_status, expected, "bootstrap"
                    )

    def test_bootstrap_phase_uses_initial_admin_credential_only_until_services_are_provisioned(self):
        values = {
            "OBS_BOOTSTRAP_SECRET": "b" * 32,
            "OBS_ROUTER_CREDENTIAL": "r" * 32,
            "OBS_FORMS_CREDENTIAL": "f" * 32,
            "OBS_CONTENT_CREDENTIAL": "c" * 32,
            "OBS_WEBSITE_CREDENTIAL": "w" * 32,
        }

        bootstrap_values = COMPOSE_ACCEPTANCE.bootstrap_service_credentials(values)

        self.assertEqual(bootstrap_values["OBS_ROUTER_CREDENTIAL"], values["OBS_BOOTSTRAP_SECRET"])
        self.assertEqual(bootstrap_values["OBS_FORMS_CREDENTIAL"], values["OBS_BOOTSTRAP_SECRET"])
        self.assertEqual(bootstrap_values["OBS_CONTENT_CREDENTIAL"], values["OBS_BOOTSTRAP_SECRET"])
        self.assertEqual(bootstrap_values["OBS_WEBSITE_CREDENTIAL"], values["OBS_BOOTSTRAP_SECRET"])
        self.assertEqual(values["OBS_ROUTER_CREDENTIAL"], "r" * 32, "input values must not be mutated")

    def test_provisioned_service_credentials_are_distinct_from_bootstrap_and_each_other(self):
        values = {"OBS_BOOTSTRAP_SECRET": "b" * 32}
        services = {
            "router": {"id": "11111111-1111-4111-8111-111111111111", "credential": "router-credential-" + "r" * 32},
            "forms": {"id": "22222222-2222-4222-8222-222222222222", "credential": "forms-credential-" + "f" * 32},
            "content": {"id": "33333333-3333-4333-8333-333333333333", "credential": "content-credential-" + "c" * 32},
            "website": {"id": "44444444-4444-4444-8444-444444444444", "credential": "website-credential-" + "w" * 32},
        }

        provisioned = COMPOSE_ACCEPTANCE.with_provisioned_service_credentials(values, services)

        self.assertEqual(provisioned["OBS_ROUTER_CREDENTIAL"], services["router"]["credential"])
        self.assertEqual(provisioned["OBS_FORMS_CREDENTIAL"], services["forms"]["credential"])
        self.assertEqual(provisioned["OBS_CONTENT_CREDENTIAL"], services["content"]["credential"])
        self.assertEqual(provisioned["OBS_WEBSITE_CREDENTIAL"], services["website"]["credential"])
        self.assertEqual(len(set(provisioned[key] for key in COMPOSE_ACCEPTANCE.SERVICE_CREDENTIAL_KEYS)), 4)
        self.assertNotIn(values["OBS_BOOTSTRAP_SECRET"], [provisioned[key] for key in COMPOSE_ACCEPTANCE.SERVICE_CREDENTIAL_KEYS])

    def test_provisioned_service_credentials_reject_missing_duplicate_or_invalid_credentials(self):
        values = {"OBS_BOOTSTRAP_SECRET": "b" * 32}
        valid = {
            "router": {"id": "11111111-1111-4111-8111-111111111111", "credential": "router-credential-" + "r" * 32},
            "forms": {"id": "22222222-2222-4222-8222-222222222222", "credential": "forms-credential-" + "f" * 32},
            "content": {"id": "33333333-3333-4333-8333-333333333333", "credential": "content-credential-" + "c" * 32},
            "website": {"id": "44444444-4444-4444-8444-444444444444", "credential": "website-credential-" + "w" * 32},
        }
        cases = (
            {},
            {**valid, "media": {"credential": "media-credential-" + "m" * 32}},
            {**valid, "forms": {"credential": valid["router"]["credential"]}},
            {**valid, "content": {**valid["content"], "id": valid["router"]["id"]}},
            {**valid, "content": {"credential": "short"}},
            {**valid, "router": {"credential": values["OBS_BOOTSTRAP_SECRET"]}},
            {**valid, "content": {"credential": " c" * 20}},
        )

        for services in cases:
            with self.subTest(services=services):
                with self.assertRaises(COMPOSE_ACCEPTANCE.AcceptanceError):
                    COMPOSE_ACCEPTANCE.with_provisioned_service_credentials(values, services)

    def test_linux_release_version_is_read_from_os_release(self):
        version = COMPOSE_ACCEPTANCE.parse_os_release_version(
            'NAME="Ubuntu"\nVERSION="22.04.5 LTS"\nVERSION_ID="22.04"\n'
        )

        self.assertEqual(version, "22.04")

    def test_openobserve_password_meets_root_password_policy(self):
        password = COMPOSE_ACCEPTANCE.make_openobserve_password()

        self.assertGreaterEqual(len(password), 8)
        self.assertLessEqual(len(password), 128)
        self.assertRegex(password, r"[a-z]")
        self.assertRegex(password, r"[A-Z]")
        self.assertRegex(password, r"[0-9]")
        self.assertRegex(password, r"[^A-Za-z0-9]")

    def test_staging_cleanup_requires_matching_run_sentinel(self):
        with tempfile.TemporaryDirectory() as temporary_directory:
            root = Path(temporary_directory) / "zubrium"
            root.mkdir()
            (root / ".website-engine-qa-run").write_text("run-123\n", encoding="utf-8")
            script = COMPOSE_ACCEPTANCE.staging_cleanup_script(root)

            result = subprocess.run(
                [sys.executable, "-c", script, str(root), "other-run"],
                text=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                check=False,
            )

            self.assertNotEqual(result.returncode, 0)
            self.assertTrue(root.exists(), "a mismatched sentinel must preserve the staging directory")

    def test_staging_cleanup_removes_only_matching_run_root(self):
        with tempfile.TemporaryDirectory() as temporary_directory:
            root = Path(temporary_directory) / "zubrium"
            root.mkdir()
            (root / ".website-engine-qa-run").write_text("run-123\n", encoding="utf-8")
            (root / "prerender").mkdir()
            script = COMPOSE_ACCEPTANCE.staging_cleanup_script(root)

            result = subprocess.run(
                [sys.executable, "-c", script, str(root), "run-123"],
                text=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                check=False,
            )

            self.assertEqual(result.returncode, 0, result.stdout)
            self.assertFalse(root.exists())

    def test_sandbox_probe_keeps_the_production_isolation_contract(self):
        args = COMPOSE_ACCEPTANCE.sandbox_probe_args("sha256:" + "a" * 64, "probe-run-123")

        for expected in (
            "--tlsverify",
            "--network",
            "none",
            "--read-only",
            "--cap-drop",
            "ALL",
            "no-new-privileges:true",
            f"seccomp={COMPOSE_ACCEPTANCE.SANDBOX_PROBE_DIRECTORY}/seccomp.json",
            "--cpus",
            "1",
            "--memory",
            "536870912",
            "--memory-swap",
            "536870912",
            "--pids-limit",
            "128",
            "type=bind,src=/var/lib/zubrium/prerender/qa-probe,dst=/input,readonly",
            "pwuser",
            "probe",
        ):
            self.assertIn(expected, args)
        self.assertIn("--host=tcp://sandbox-executor:2376", args)
        self.assertEqual(args[-3], "sha256:" + "a" * 64)

    def test_sandbox_mount_probe_uses_the_same_limits_before_running_node(self):
        image_id = "sha256:" + "b" * 64
        args = COMPOSE_ACCEPTANCE.sandbox_mount_probe_args(image_id, "mount-probe-run-123")

        self.assertEqual(args[-3], image_id)
        self.assertEqual(args[args.index("--entrypoint") + 1], "/bin/sh")
        self.assertIn("id", args[-1])
        self.assertIn("/usr/bin/stat", args[-1])
        self.assertIn("/input/runner.mjs", args[-1])
        for expected in (
            "--tlsverify",
            "--network",
            "none",
            "--read-only",
            "--cap-drop",
            "ALL",
            "no-new-privileges:true",
            f"seccomp={COMPOSE_ACCEPTANCE.SANDBOX_PROBE_DIRECTORY}/seccomp.json",
            "--cpus",
            "1",
            "--memory",
            "536870912",
            "--pids-limit",
            "128",
        ):
            self.assertIn(expected, args)

    def test_sandbox_probe_input_directory_matches_production_read_mode(self):
        self.assertEqual(COMPOSE_ACCEPTANCE.SANDBOX_PROBE_DIRECTORY_MODE, "0755")

    def test_sandbox_probe_cleanup_script_has_valid_shell_syntax(self):
        names = ("mount-probe-run-123", "probe-run-123")
        script = COMPOSE_ACCEPTANCE.sandbox_probe_cleanup_script(names)

        result = subprocess.run(
            ["/bin/sh", "-n", "-c", script],
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            check=False,
        )

        self.assertEqual(result.returncode, 0, result.stdout)
        for name in names:
            self.assertIn(name, script)


if __name__ == "__main__":
    unittest.main()
