import importlib.util
from pathlib import Path
import re
import socket
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


RUNNER = Path(__file__).with_name("run-compose-acceptance.py")
SPEC = importlib.util.spec_from_file_location("compose_acceptance", RUNNER)
assert SPEC is not None and SPEC.loader is not None
COMPOSE_ACCEPTANCE = importlib.util.module_from_spec(SPEC)
with patch.object(sys, "path", [str(RUNNER.parent), *sys.path]):
    SPEC.loader.exec_module(COMPOSE_ACCEPTANCE)


class ComposeAcceptanceHelperTests(unittest.TestCase):
    def test_coordinator_transition_waits_and_fails_closed(self):
        runner = COMPOSE_ACCEPTANCE.ComposeAcceptance.__new__(COMPOSE_ACCEPTANCE.ComposeAcceptance)
        with patch.object(runner, "coordinator_transition_count", side_effect=[2, 1, 0]) as count, \
             patch.object(COMPOSE_ACCEPTANCE.time, "sleep") as sleep:
            runner.wait_coordinator_transition(False, 10)
            self.assertEqual(count.call_count, 3)
            self.assertEqual(sleep.call_count, 2)
        with patch.object(runner, "coordinator_transition_count", return_value=1):
            with self.assertRaisesRegex(COMPOSE_ACCEPTANCE.AcceptanceError, "active instance leases"):
                runner.wait_coordinator_transition(True, 0)

    def test_media_reconciliation_redaction(self):
        logs = ("WARN media reconciliation failed stage=media_root reason=failed cookie=private\n"
                "WARN media reconciliation failed stage=media_secret reason=failed\n")
        self.assertEqual(COMPOSE_ACCEPTANCE.archive_diagnostics(logs), ["stage=media_root reason=failed"])

    def test_archive_log_formats_and_redaction(self):
        logs = ('2026/12/26 WARN archive import failed stage=manifest reason=failed secret=private\n'
                'level=WARN msg="archive task dispatch failed" stage=decode reason=invalid_payload\n'
                'WARN archive import failed stage=private reason=failed\n')
        self.assertEqual(COMPOSE_ACCEPTANCE.archive_diagnostics(logs),
                         ["stage=manifest reason=failed", "stage=decode reason=invalid_payload"])

    def test_browser_ledger_requires_every_independent_subcheck(self):
        expected = {"UI-POL-013", "WEB-030"}
        output = "PASS WEB-030\nPASS UI-POL-013\nPASS UI-POL-013\n"
        self.assertEqual(COMPOSE_ACCEPTANCE.browser_ledger_counts(output, expected),
                         (3, ["UI-POL-013 (2/3)"]))
        self.assertEqual(COMPOSE_ACCEPTANCE.browser_ledger_counts(output + "PASS UI-POL-013\n", expected), (4, []))

    def test_browser_config_binds_only_validated_fixture_targets(self):
        state = {
            "fileSetID": "55555555-5555-4555-8555-555555555555",
            "pageID": "11111111-1111-4111-8111-111111111111",
            "snapshotID": "22222222-2222-4222-8222-222222222222",
            "routes": [{"id": "33333333-3333-4333-8333-333333333333"}],
            "locales": ["en-US", "de-DE"],
        }
        source = "service:\n  name: test\n\nhttp:\n  listen_address: 127.0.0.1:8080\n"
        result = COMPOSE_ACCEPTANCE.inject_browser_config(source, state)
        self.assertEqual(result.count("route_id:"), 2)
        self.assertEqual(result.count("page_id:"), 1)
        self.assertIn("retirement:\n  website_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL", result)
        self.assertIn("        - 33333333-3333-4333-8333-333333333333", result)
        for invalid in (
            {**state, "pageID": "invalid"},
            {**state, "routes": [state["routes"][0], state["routes"][0]]},
            {**state, "routes": [{"id": []}]},
            {**state, "locales": ["invalid locale"]},
        ):
            with self.assertRaises(COMPOSE_ACCEPTANCE.AcceptanceError):
                COMPOSE_ACCEPTANCE.inject_browser_config(source, invalid)

    def test_observability_profile_reserves_publication_bridge_capacity(self):
        config = (RUNNER.parents[2] / "main/config.observability.yaml.example").read_text(encoding="utf-8")
        match = re.search(
            r"(?m)^  publication:\n    concurrency:\n      enabled: true\n(?:      #[^\n]*\n)*      limit: (\d+)$",
            config,
        )

        self.assertIsNotNone(match, "observability profile must configure the publication worker pool")
        self.assertGreaterEqual(
            int(match.group(1)),
            3,
            "two route builds need a free Website worker slot for nested Content bridge roots",
        )

    def test_compose_website_service_identity_can_start_durable_builds(self):
        setup = (RUNNER.parents[2] / "tests/e2e/setup.mjs").read_text(encoding="utf-8")
        match = re.search(r'\{ key: "website",[^\n]*group_access: \{([^}]*)\} \}', setup)

        self.assertIsNotNone(match, "Compose E2E must provision the Website service identity")
        self.assertRegex(
            match.group(1).strip(),
            r"(?:^|,)\s*coordinator_jobs:\s*2(?:\s*,|$)",
            "Website publication builds require write access to the configured Coordinator group",
        )

    def test_compose_commands_use_the_explicit_serial_parallel_limit(self):
        acceptance = COMPOSE_ACCEPTANCE.ComposeAcceptance.__new__(COMPOSE_ACCEPTANCE.ComposeAcceptance)
        acceptance.project = "website-qa-r255-12345-1"
        acceptance.workspace = Path("/checkout")
        acceptance.env_file = Path("/tmp/run/compose.env")
        acceptance.override_file = Path("/tmp/run/compose.override.yaml")
        acceptance.command = lambda args, **kwargs: (args, kwargs)

        args, _ = acceptance.compose("up", "-d", "obs-minio")

        self.assertEqual(args[0:4], ["docker", "compose", "--parallel", "1"])

    def test_cleanup_port_check_detects_active_listener_and_closed_port(self):
        listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        listener.bind(("127.0.0.1", 0))
        listener.listen()
        port = listener.getsockname()[1]
        try:
            self.assertTrue(COMPOSE_ACCEPTANCE.loopback_port_is_listening(port))
        finally:
            listener.close()

        self.assertFalse(COMPOSE_ACCEPTANCE.loopback_port_is_listening(port))

    def test_feature_provider_config_is_run_scoped_complete_and_inserted_once(self):
        source = "service:\n  name: test\n\nhttp:\n  listen_address: 127.0.0.1:8080\n"
        bindings = [
            {
                "route_id": "11111111-1111-4111-8111-111111111111",
                "page_snapshot_id": "22222222-2222-4222-8222-222222222222",
                "locale": "en-US",
            },
            {
                "route_id": "33333333-3333-4333-8333-333333333333",
                "page_snapshot_id": "44444444-4444-4444-8444-444444444444",
                "locale": "en-US",
            },
        ]

        result = COMPOSE_ACCEPTANCE.inject_provider_config(
            source,
            "55555555-5555-4555-8555-555555555555",
            "/var/lib/zubrium/feature-import",
            bindings,
        )

        self.assertIn("feature_import:\n  target_file_set_id: 55555555-5555-4555-8555-555555555555\n", result)
        self.assertIn("  staging_directory: /var/lib/zubrium/feature-import\n", result)
        self.assertIn("  service_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL\n", result)
        self.assertIn("publication:\n  bindings:\n", result)
        self.assertEqual(result.count("\nhttp:\n"), 1)
        self.assertLess(result.index("feature_import:"), result.index("http:"))
        self.assertEqual(result.count("route_id:"), 2)

        import_only = COMPOSE_ACCEPTANCE.inject_provider_config(
            source,
            "55555555-5555-4555-8555-555555555555",
            "/var/lib/zubrium/feature-import",
        )
        self.assertIn("feature_import:", import_only)
        self.assertNotIn("publication:", import_only)

    def test_feature_provider_config_rejects_noncanonical_or_duplicate_targets(self):
        source = "http:\n  listen_address: 127.0.0.1:8080\n"
        binding = {
            "route_id": "11111111-1111-4111-8111-111111111111",
            "page_snapshot_id": "22222222-2222-4222-8222-222222222222",
            "locale": "en-US",
        }
        common = (source, "55555555-5555-4555-8555-555555555555", "/var/lib/zubrium/feature-import")

        with self.assertRaisesRegex(COMPOSE_ACCEPTANCE.AcceptanceError, "canonical UUID"):
            COMPOSE_ACCEPTANCE.inject_provider_config(
                *common, [{**binding, "route_id": "not-a-uuid"}]
            )
        with self.assertRaisesRegex(COMPOSE_ACCEPTANCE.AcceptanceError, "duplicate publication target"):
            COMPOSE_ACCEPTANCE.inject_provider_config(*common, [binding, binding])
        with self.assertRaisesRegex(COMPOSE_ACCEPTANCE.AcceptanceError, "already contains"):
            COMPOSE_ACCEPTANCE.inject_provider_config(
                "feature_import:\n  old: true\n\nhttp:\n", *common[1:], [binding]
            )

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
