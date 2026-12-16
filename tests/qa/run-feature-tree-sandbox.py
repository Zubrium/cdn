#!/usr/bin/env python3
"""Run the feature-tree worker test inside the existing disposable Compose gate.

Only supported on the fresh GitHub-hosted runner accepted by ComposeAcceptance.
The worker talks to that run's private mTLS executor.
"""
import importlib.util
import os
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("compose_acceptance", ROOT / "tests/qa/run-compose-acceptance.py")
if spec is None or spec.loader is None:
    raise SystemExit("Cannot load the disposable Compose runner")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class FeatureTreeAcceptance(module.ComposeAcceptance):
    def run_sandbox_probe(self, executor_id: str) -> None:
        super().run_sandbox_probe(executor_id)
        if not self.image_id or not self.staging_created:
            raise module.AcceptanceError("Run-scoped sandbox is unavailable")
        name = f"website-tree-qa-{os.environ['GITHUB_RUN_ID']}-{os.environ['GITHUB_RUN_ATTEMPT']}"
        docker = ["docker", "--context", self.context]
        inspect = docker + ["container", "inspect", name]
        if self.command(inspect, check=False).returncode == 0:
            raise module.AcceptanceError("Feature-tree runner name already exists")
        overlay = self.run_root / "feature-tree-overlay.json"
        overlay.write_text(self.command(["python3", str(ROOT / "tests/go-overlay.py")]).stdout, encoding="utf-8")
        overlay.chmod(0o600)
        self.append("preflight-manifest.txt",
                    f"tree_runner={name}\ntree_runner_network={self.project}_default\n"
                    f"tree_runner_checkout={self.workspace} (read-only)\n"
                    f"tree_runner_overlay={overlay} (read-only)\n"
                    f"tree_runner_staging={module.STAGING_ROOT} (shared with executor)\n"
                    f"tree_runner_tls={self.client_tls} (read-only)\n"
                    f"tree_runner_image=golang:1.26-alpine\n"
                    f"tree_sandbox_image={self.image_id}\n")
        command = docker + [
            "run", "--rm", "--name", name, "--label", f"website.tree-qa-run={self.run_id}",
            "--network", f"{self.project}_default", "--cpus", "2", "--memory", "2g", "--pids-limit", "256",
            "--mount", f"type=bind,src={self.workspace},dst={self.workspace},readonly",
            "--mount", f"type=bind,src={overlay},dst=/tree-overlay.json,readonly",
            "--mount", f"type=bind,src={module.STAGING_ROOT},dst={module.STAGING_ROOT}",
            "--mount", f"type=bind,src={self.client_tls},dst=/run/secrets/tree-qa,readonly",
            "--workdir", str(self.workspace / "workers/prerender"),
            "--env", f"WEBSITE_QA_PRERENDER_IMAGE={self.image_id}",
            "--env", f"WEBSITE_QA_TREE_STAGING={module.STAGING_CHILD}",
            "--env", "WEBSITE_TEST_SANDBOX_DOCKER_BINARY=/usr/bin/docker",
            "--env", "WEBSITE_TEST_SANDBOX_DOCKER_HOST=tcp://sandbox-executor:2376",
            "--env", "WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE=/run/secrets/tree-qa/ca.pem",
            "--env", "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE=/run/secrets/tree-qa/client.pem",
            "--env", "WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE=/run/secrets/tree-qa/client-key.pem",
            "golang:1.26-alpine", "/bin/sh", "-ec",
            "apk add --no-cache docker-cli >/dev/null; "
            "go test -count=1 -v -overlay=/tree-overlay.json -run '^TestDockerFeatureTreePublishesTwoPages$' .",
        ]
        try:
            self.command(command, timeout=1200, evidence_name="feature-tree-docker.txt")
            self.append("feature-tree-docker.txt", "scenario=TREE-009,011 input=two fixture plans expected=valid immutable artifacts result=PASS denominator=2/2\n")
        finally:
            result = self.command(docker + ["container", "inspect", "--format",
                '{{index .Config.Labels "website.tree-qa-run"}}', name], check=False)
            if result.returncode == 0:
                if result.stdout.strip() != self.run_id:
                    self.cleanup_errors.append("Feature-tree runner label mismatch; preserved")
                else:
                    self.command(docker + ["container", "rm", "--force", name], check=False, evidence_name="feature-tree-cleanup.txt")
            remaining = self.command(inspect, check=False).returncode == 0
            self.append("feature-tree-cleanup.txt", f"runner_remaining={str(remaining).lower()}\n")
            if remaining:
                self.cleanup_errors.append("Feature-tree runner remains")


if __name__ == "__main__":
    try:
        raise SystemExit(FeatureTreeAcceptance().run())
    except module.AcceptanceError as error:
        print(error, file=sys.stderr)
        raise SystemExit(1)
