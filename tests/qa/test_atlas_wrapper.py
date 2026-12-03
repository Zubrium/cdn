from importlib.util import module_from_spec, spec_from_file_location
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch


WRAPPER_PATH = Path(__file__).parent / "docker" / "atlas-wrapper.py"
SPEC = spec_from_file_location("website_engine_atlas_wrapper", WRAPPER_PATH)
if SPEC is None or SPEC.loader is None:
    raise RuntimeError("could not load Atlas wrapper")
WRAPPER = module_from_spec(SPEC)
SPEC.loader.exec_module(WRAPPER)


class AtlasWrapperPathTests(unittest.TestCase):
    def test_file_url_path_decodes_workspace_spaces(self):
        with tempfile.TemporaryDirectory(prefix="atlas stage ") as temporary:
            stage = Path(temporary) / "migration files"
            stage.mkdir()
            config = stage / "atlas.hcl"
            config.write_text("env {}", encoding="utf-8")

            resolved = WRAPPER.local_file_path(config.as_uri())

            self.assertEqual(resolved, config)
            self.assertTrue(resolved.parent.is_dir())


class AtlasWrapperDockerBoundaryTests(unittest.TestCase):
    def test_version_uses_explicit_disposable_context_and_sanitized_config(self):
        with tempfile.TemporaryDirectory(prefix="atlas docker config ") as temporary:
            config = Path(temporary) / "config.json"
            config.write_text('{"auths":{}}', encoding="utf-8")
            environment = {"DOCKER_CONTEXT": "colima-codex-r148-routercas", "DOCKER_CONFIG": temporary}
            result = subprocess.CompletedProcess([], 0, stdout="atlas version v1.3.0\n", stderr="")
            with patch.dict(os.environ, environment, clear=False):
                with patch.object(WRAPPER.sys, "argv", [str(WRAPPER_PATH), "version"]):
                    with patch.object(WRAPPER.subprocess, "run", return_value=result) as run:
                        self.assertEqual(WRAPPER.main(), 0)

            command = run.call_args.args[0]
            self.assertEqual(command[:4], ["docker", "--context", "colima-codex-r148-routercas", "run"])
            self.assertEqual(run.call_args.kwargs["env"]["DOCKER_CONFIG"], temporary)

    def test_migration_uses_the_same_context_and_sanitized_config(self):
        with tempfile.TemporaryDirectory(prefix="atlas migration stage ") as stage_dir:
            with tempfile.TemporaryDirectory(prefix="atlas docker config ") as config_dir:
                stage = Path(stage_dir)
                config = stage / "atlas.hcl"
                config.write_text("env {}", encoding="utf-8")
                Path(config_dir, "config.json").write_text('{"auths":{}}', encoding="utf-8")
                environment = {
                    "DOCKER_CONTEXT": "colima-codex-r148-routercas",
                    "DOCKER_CONFIG": config_dir,
                    "ZUBRIUM_CORE_DATABASE_URL": "postgres://runtime@127.0.0.1:55432/platform",
                    "ZUBRIUM_CORE_MIGRATION_DATABASE_URL": "postgres://migrate@127.0.0.1:55432/platform",
                    "ZUBRIUM_CORE_MIGRATION_DIR": (stage / "migrations").as_uri(),
                }
                with patch.dict(os.environ, environment, clear=False):
                    with patch.object(WRAPPER.sys, "argv", [str(WRAPPER_PATH), "migrate", "apply", "--config", config.as_uri()]):
                        with patch.object(WRAPPER.subprocess, "call", return_value=0) as call:
                            self.assertEqual(WRAPPER.main(), 0)

                command = call.call_args.args[0]
                self.assertEqual(command[:4], ["docker", "--context", "colima-codex-r148-routercas", "run"])
                self.assertIn(f"{stage}:/atlas-stage:ro", command)
                self.assertEqual(call.call_args.kwargs["env"]["DOCKER_CONFIG"], config_dir)


if __name__ == "__main__":
    unittest.main()
