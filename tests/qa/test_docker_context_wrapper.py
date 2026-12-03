import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


WRAPPER_MODULE_PATH = Path(__file__).parent / "docker" / "context_wrapper.py"
SPEC = importlib.util.spec_from_file_location("website_engine_context_wrapper", WRAPPER_MODULE_PATH)
if SPEC is None or SPEC.loader is None:
    raise RuntimeError("could not load Docker context wrapper helper")
WRAPPER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(WRAPPER)


class DockerContextWrapperTests(unittest.TestCase):
    def test_generated_wrapper_pins_context_and_sanitized_config(self):
        with tempfile.TemporaryDirectory(prefix="website docker context ") as temporary:
            root = Path(temporary)
            real_docker = root / "docker"
            capture = root / "docker-invocation.txt"
            config_dir = root / "private docker config"
            config_dir.mkdir()
            (config_dir / "config.json").write_text('{"auths":{}}', encoding="utf-8")
            real_docker.write_text(
                "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$DOCKER_CONTEXT\" \"$DOCKER_CONFIG\" \"$*\" > \"$DOCKER_CAPTURE\"\n",
                encoding="utf-8",
            )
            real_docker.chmod(0o700)
            wrapper = root / "sandbox-docker"

            WRAPPER.write_context_wrapper(wrapper, real_docker, "colima-qa-test", config_dir)

            environment = os.environ.copy()
            environment.update(
                {
                    "DOCKER_CONTEXT": "default",
                    "DOCKER_CONFIG": "/does/not/exist",
                    "DOCKER_CAPTURE": str(capture),
                }
            )
            result = subprocess.run(
                [str(wrapper), "run", "--rm", "image"],
                env=environment,
                capture_output=True,
                text=True,
                check=False,
            )

            self.assertEqual(result.returncode, 0, result.stderr)
            invocation = capture.read_text(encoding="utf-8").strip()
            self.assertEqual(
                invocation,
                f"colima-qa-test|{config_dir}|--context colima-qa-test run --rm image",
            )
            self.assertTrue(wrapper.stat().st_mode & 0o100)

    def test_wrapper_rejects_default_context(self):
        with tempfile.TemporaryDirectory(prefix="website docker context ") as temporary:
            root = Path(temporary)
            config_dir = root / "config"
            config_dir.mkdir()
            (config_dir / "config.json").write_text('{"auths":{}}', encoding="utf-8")
            docker = root / "docker"
            docker.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            docker.chmod(0o700)

            with self.assertRaisesRegex(ValueError, "default"):
                WRAPPER.write_context_wrapper(root / "wrapper", docker, "default", config_dir)


if __name__ == "__main__":
    unittest.main()
