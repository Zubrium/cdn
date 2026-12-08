import os
from pathlib import Path
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
UP = ROOT / "tests" / "qa" / "docker" / "up.sh"
DOWN = ROOT / "tests" / "qa" / "docker" / "down.sh"


class DockerContextBoundaryTests(unittest.TestCase):
    def test_up_refuses_missing_or_default_context(self):
        for context in (None, "default"):
            with self.subTest(context=context), tempfile.TemporaryDirectory(prefix="website qa context ") as temporary:
                environment = os.environ.copy()
                environment["TMPDIR"] = temporary
                if context is None:
                    environment.pop("DOCKER_CONTEXT", None)
                else:
                    environment["DOCKER_CONTEXT"] = context

                result = subprocess.run(
                    ["/bin/sh", str(UP)],
                    cwd=ROOT,
                    env=environment,
                    capture_output=True,
                    text=True,
                    check=False,
                )

                self.assertNotEqual(result.returncode, 0)
                self.assertIn("Docker context", result.stderr)
                self.assertEqual(list(Path(temporary).iterdir()), [])

    def test_down_refuses_default_context(self):
        with tempfile.TemporaryDirectory(prefix="website qa context ") as temporary:
            environment = os.environ.copy()
            environment.update({"TMPDIR": temporary, "DOCKER_CONTEXT": "default"})

            result = subprocess.run(
                ["/bin/sh", str(DOWN), "missing-run"],
                cwd=ROOT,
                env=environment,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertNotEqual(result.returncode, 0)
            self.assertIn("default Docker context is forbidden", result.stderr)
            self.assertEqual(list(Path(temporary).iterdir()), [])

    def test_down_uses_explicit_context_and_removes_only_its_boundary_files(self):
        with tempfile.TemporaryDirectory(prefix="website qa context ") as temporary:
            root = Path(temporary)
            run_id = "ctx-boundary"
            context = "colima-qa-boundary"
            config_dir = root / f"website-qa-docker-config-{run_id}"
            wrapper = root / f"website-qa-atlas-wrapper-{run_id}.py"
            docker_wrapper = config_dir / "context-wrapper"
            env_file = root / f"website-qa-{run_id}.env"
            config_dir.mkdir(mode=0o700)
            (config_dir / "config.json").write_text('{"auths":{}}', encoding="utf-8")
            sandbox_tls = config_dir / "sandbox-tls"
            sandbox_tls.mkdir(mode=0o700)
            for name in ("ca.pem", "client.pem", "client-key.pem"):
                tls_file = sandbox_tls / name
                tls_file.write_text("disposable TLS fixture\n", encoding="utf-8")
                tls_file.chmod(0o600)
            docker_wrapper.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            docker_wrapper.chmod(0o700)
            wrapper.write_text("#!/usr/bin/env python3\n", encoding="utf-8")
            wrapper.chmod(0o700)
            env_file.write_text(
                "\n".join(
                    (
                        f"WEBSITE_TEST_RUN_ID={run_id}",
                        f"DOCKER_CONTEXT={context}",
                        f'DOCKER_CONFIG="{config_dir}"',
                        f"WEBSITE_QA_DOCKER_CONTEXT={context}",
                        f'TEST_ATLAS_BINARY="{wrapper}"',
                        f'WEBSITE_TEST_DOCKER_BINARY="{docker_wrapper}"',
                    )
                )
                + "\n",
                encoding="utf-8",
            )
            env_file.chmod(0o600)

            fake_bin = root / "bin"
            fake_bin.mkdir()
            capture = root / "docker-calls.txt"
            fake_docker = fake_bin / "docker"
            fake_docker.write_text(
                "#!/bin/sh\nprintf '%s|%s\\n' \"${DOCKER_CONFIG:-}\" \"$*\" >> \"$DOCKER_CAPTURE\"\n",
                encoding="utf-8",
            )
            fake_docker.chmod(0o700)
            environment = os.environ.copy()
            environment.update(
                {
                    "TMPDIR": temporary,
                    "DOCKER_CONTEXT": context,
                    "DOCKER_CAPTURE": str(capture),
                    "PATH": str(fake_bin) + os.pathsep + environment["PATH"],
                    "WEBSITE_TEST_RUN_ID": run_id,
                }
            )

            result = subprocess.run(
                ["/bin/sh", str(DOWN), run_id],
                cwd=ROOT,
                env=environment,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertEqual(result.returncode, 0, result.stderr)
            calls = capture.read_text(encoding="utf-8").splitlines()
            self.assertEqual(len(calls), 2)
            self.assertTrue(all(call.startswith(f"{config_dir}|--context {context} ") for call in calls))
            self.assertIn("compose", calls[1])
            self.assertFalse(env_file.exists())
            self.assertFalse(config_dir.exists())
            self.assertFalse(wrapper.exists())
            self.assertFalse(docker_wrapper.exists())


if __name__ == "__main__":
    unittest.main()
