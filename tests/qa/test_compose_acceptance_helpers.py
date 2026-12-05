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
