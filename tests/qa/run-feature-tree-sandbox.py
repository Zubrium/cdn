#!/usr/bin/env python3
"""Run the feature-tree worker test inside the existing disposable Compose gate.

Only supported on the fresh GitHub-hosted runner accepted by ComposeAcceptance.
The worker talks to that run's private mTLS executor.
"""
import importlib.util
import os
from pathlib import Path
import sys
import json
import socket
import time
import uuid
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("compose_acceptance", ROOT / "tests/qa/run-compose-acceptance.py")
if spec is None or spec.loader is None:
    raise SystemExit("Cannot load the disposable Compose runner")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class FeatureTreeAcceptance(module.ComposeAcceptance):
    def __init__(self) -> None:
        super().__init__()
        self.tree_product_passed = False

    def browser_status(self) -> str:
        return ("feature-tree-product-browser=" +
                ("PASS (2/2 pages; 2/2 Lighthouse routes; Admin conflict and publication checked)"
                 if self.tree_product_passed else "NOT PASS"))

    def ensure_port_free(self, port: int) -> None:
        # A recently stopped listener can leave TCP TIME_WAIT connections.
        # SO_REUSEADDR permits binding in that state while still rejecting an
        # active listener on the same address.
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
            listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            try:
                listener.bind(("127.0.0.1", port))
                listener.listen(1)
            except OSError as error:
                raise module.AcceptanceError(f"loopback port {port} is already in use: {error}") from error

    def enable_tree_import(self) -> None:
        # Provision a dedicated FileSet and worker principal on this disposable stack.
        def create(path, body):
            req = urllib.request.Request("http://127.0.0.1:18080" + path, data=json.dumps(body).encode(),
                headers={"Authorization": "Bearer " + self.values["OBS_BOOTSTRAP_SECRET"], "Content-Type": "application/json"},
                method="POST")
            with urllib.request.urlopen(req, timeout=60) as response:
                return json.load(response)

        self.append("preflight-manifest.txt",
                    f"tree_import_fileset=website-tree-{self.run_id} (new disposable FileSet)\n"
                    f"tree_import_principal=Website tree archive {self.run_id} (new disposable principal)\n"
                    f"tree_import_staging={module.PROVIDER_FIXTURE_STAGING} (0700, run-owned)\n")
        file_set = create("/api/files/sets", {"namespace": "tree-qa", "name": "website-tree-" + self.run_id,
                                             "managementGroup": "features"})
        principal = create("/api/admin/principals", {"name": "Website tree archive " + self.run_id,
                            "can_manage_administrators": False, "group_access": {"features": 2}})
        import uuid
        uuid.UUID(file_set["id"])
        credential = principal["credential"]
        if not isinstance(credential, str) or not 32 <= len(credential) <= 512 or any(c in credential for c in "\r\n\x00"):
            raise module.AcceptanceError("Invalid disposable archive credential")
        self.secrets.append(credential)
        self.values["OBS_TREE_ARCHIVE_CREDENTIAL"] = credential
        self.env_file.write_text("".join(f"{key}={value}\n" for key, value in self.values.items()), encoding="utf-8")
        self.env_file.chmod(0o600)
        staging = module.PROVIDER_FIXTURE_STAGING
        text = module.inject_provider_config(self.base_config_text, file_set["id"], str(staging))
        old = (f"  staging_directory: {staging}\n"
               "  service_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL\n")
        if text.count(old) != 1:
            raise module.AcceptanceError("Unexpected feature-import credential configuration")
        text = text.replace(old, old.replace("ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL",
                                             "ZUBRIUM_FEATURE_IMPORT_SERVICE_CREDENTIAL"), 1)
        temporary = self.run_root / "config.tree.yaml.tmp"
        with temporary.open("x", encoding="utf-8") as output:
            output.write(text)
        temporary.chmod(0o400)
        self.command(["sudo", "chown", "1000:1000", str(temporary)])
        os.replace(temporary, self.config_file)
        self.record("config-tree-import.yaml", text)
        override = self.override_file.read_text(encoding="utf-8")
        marker = "      ZUBRIUM_BUILD_IDENTITY:"
        if override.count(marker) != 1:
            raise module.AcceptanceError("Unexpected disposable Compose override")
        self.override_file.write_text(override.replace(marker,
            "      ZUBRIUM_FEATURE_IMPORT_SERVICE_CREDENTIAL: ${OBS_TREE_ARCHIVE_CREDENTIAL:?set disposable archive credential}\n" + marker),
            encoding="utf-8")
        self.compose("config", "--quiet", timeout=60, evidence_name="tree-import-config-check.txt")
        self.compose("up", "-d", "--force-recreate", "zubrium-obs", timeout=300, evidence_name="tree-import-start.txt")
        self.wait_service("zubrium-obs", "running", timeout=60)
        health, identity = self.wait_http("/healthz")
        ready, _ = self.wait_http("/readyz")
        module.validate_health_readiness(health, identity, ready, self.values["WEBSITE_QA_BUILD_IDENTITY"], "tree import")
        self.append("tree-import-start.txt", f"fileset={file_set['id']} principal={principal['id']} readiness=204\n")

    def run_provider_acceptance(self, provider_state_file: Path) -> None:
        # The feature-tree contract replaces the legacy provider fixture flow.
        self.enable_tree_import()
        zips = self.run_root / "feature-tree-zips"
        self.append("preflight-manifest.txt",
                    f"tree_product_zips={zips} (run-owned)\n"
                    "tree_product_endpoints=http://127.0.0.1:18080,http://127.0.0.1:18081\n"
                    "tree_product_routes=/page/one,/page/two (new disposable Router records)\n")
        self.command(["python3", str(ROOT / "tests/fixtures/feature-trees/build.py"), str(zips)],
                     evidence_name="feature-tree-product-zips.txt")
        env = self.env.copy()
        bindings_file = self.run_root / "feature-tree-publication-bindings.json"
        env.update(TREE_QA_ZIPS=str(zips), TREE_QA_NODE_MODULES=str(self.run_root / "tree-browser/node_modules"),
                   TREE_QA_CHROME=self.browser_executable or "", TREE_QA_BINDINGS=str(bindings_file))
        try:
            self.command(["node", str(ROOT / "tests/qa/run-feature-tree-product.mjs")], env=env,
                         timeout=1800, evidence_name="feature-tree-product.txt")
        except module.AcceptanceError:
            # Allow the disposable OTLP exporter to flush the failure span
            # before the base runner collects its runtime logs.
            time.sleep(12)
            raise
        self.enable_tree_publication(bindings_file, env)
        self.tree_product_passed = True

    def enable_tree_publication(self, bindings_file: Path, env: dict) -> None:
        pages = json.loads(bindings_file.read_text(encoding="utf-8"))
        if len(pages) != 2 or pages[0]["routeID"] == pages[1]["routeID"]:
            raise module.AcceptanceError("Expected two distinct disposable routes")
        # Inject a nonexistent snapshot for the second configured route.
        # Its existing artifact must survive the failed build.
        missing = str(uuid.uuid4())
        req = urllib.request.Request("http://127.0.0.1:18080/api/admin/snapshots/" + missing,
            headers={"Authorization": "Bearer " + self.values["OBS_BOOTSTRAP_SECRET"]})
        try:
            urllib.request.urlopen(req, timeout=30).close()
            raise module.AcceptanceError("Fault-injection snapshot unexpectedly exists")
        except urllib.error.HTTPError as error:
            if error.code != 404:
                raise
        config = f"""
publication:
  website_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL
  build_timeout: 5m
  poll_interval: 1s
  bindings:
    - route_id: "{pages[0]['routeID']}"
      page_snapshot_id: "{pages[0]['snapshotID']}"
      locale: en-US
    - route_id: "{pages[1]['routeID']}"
      page_snapshot_id: "{missing}"
      locale: en-US
"""
        self.append("preflight-manifest.txt",
                    f"tree_publication_bindings={bindings_file} (run-owned)\n"
                    f"tree_publication_fault_snapshot={missing} (verified absent)\n"
                    f"tree_publication_routes={pages[0]['routeID']},{pages[1]['routeID']}\n")
        append = "import pathlib,sys; p=pathlib.Path(sys.argv[1]); p.open('a').write(sys.argv[2])"
        self.command(["sudo", "python3", "-c", append, str(self.config_file), config])
        self.compose("config", "--quiet", timeout=60, evidence_name="tree-publication-config-check.txt")
        self.compose("up", "-d", "--force-recreate", "zubrium-obs", timeout=300,
                     evidence_name="tree-publication-start.txt")
        self.wait_service("zubrium-obs", "running", timeout=60)
        health, identity = self.wait_http("/healthz")
        ready, _ = self.wait_http("/readyz")
        module.validate_health_readiness(health, identity, ready, self.values["WEBSITE_QA_BUILD_IDENTITY"], "tree publication")
        self.command(["node", str(ROOT / "tests/qa/run-feature-tree-publication.mjs")], env=env,
                     timeout=900, evidence_name="feature-tree-publication.txt")
        # Inspect the actual durable target outcomes in this run's disposable database.
        query = ("SELECT jsonb_build_object('kind', payload->>'kind', 'run', payload->>'run_id', "
                 "'route', payload->>'route_id', 'state', payload->>'state', 'error', payload->>'error_code') "
                 "FROM data.records WHERE namespace = 'main/publication' "
                 "AND payload->>'kind' IN ('publication_run','publication_target') ORDER BY record_key")
        deadline = time.monotonic() + 120
        while time.monotonic() < deadline:
            result = self.compose("exec", "-T", "obs-postgres", "psql", "-X", "-A", "-t",
                                  "-U", self.values["OBS_POSTGRES_USER"], "-d", self.values["OBS_POSTGRES_DB"],
                                  "-v", "ON_ERROR_STOP=1", "-c", query, timeout=60, check=True,
                                  evidence_name="feature-tree-publication-outcomes.txt")
            records = [json.loads(line) for line in result.stdout.splitlines() if line.startswith("{")]
            targets = {}
            for record in records:
                if record.get("kind") == "publication_target":
                    targets.setdefault(record["run"], {})[record["route"]] = record["state"]
            if any(states.get(pages[0]["routeID"]) == "success" and
                   states.get(pages[1]["routeID"]) == "failed" for states in targets.values()):
                self.append("feature-tree-publication-outcomes.txt",
                            "result=PASS denominator=1/1 durable run with successful and failed targets\n")
                return
            time.sleep(2)
        raise module.AcceptanceError("No durable publication run recorded the expected per-route outcomes")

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
        export = self.run_root / "tree-artifacts"
        export.mkdir(mode=0o777)
        export.chmod(0o777)  # The private run root is 0700; the container writes only here.
        self.append("preflight-manifest.txt",
                    f"tree_runner={name}\ntree_runner_network={self.project}_default\n"
                    f"tree_runner_checkout={self.workspace} (read-only)\n"
                    f"tree_runner_overlay={overlay} (read-only)\n"
                    f"tree_runner_staging={module.STAGING_ROOT} (shared with executor)\n"
                    f"tree_runner_tls={self.client_tls} (read-only)\n"
                    f"tree_runner_export={export} (run-owned, writable)\n"
                    f"tree_browser_dependencies={self.run_root / 'tree-browser'}\n"
                    f"tree_runner_image=golang:1.26-alpine\n"
                    f"tree_sandbox_image={self.image_id}\n")
        command = docker + [
            "run", "--rm", "--name", name, "--label", f"website.tree-qa-run={self.run_id}",
            "--network", f"{self.project}_default", "--cpus", "2", "--memory", "2g", "--pids-limit", "256",
            "--mount", f"type=bind,src={self.workspace},dst={self.workspace},readonly",
            "--mount", f"type=bind,src={overlay},dst=/tree-overlay.json,readonly",
            "--mount", f"type=bind,src={module.STAGING_ROOT},dst={module.STAGING_ROOT}",
            "--mount", f"type=bind,src={self.client_tls},dst=/run/secrets/tree-qa,readonly",
            "--mount", f"type=bind,src={export},dst=/tree-artifacts",
            "--workdir", str(self.workspace / "workers/prerender"),
            "--env", f"WEBSITE_QA_PRERENDER_IMAGE={self.image_id}",
            "--env", f"WEBSITE_QA_TREE_STAGING={module.STAGING_CHILD}",
            "--env", "WEBSITE_QA_TREE_EXPORT=/tree-artifacts",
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
            browser = self.run_root / "tree-browser"
            self.command(["npm", "install", "--prefix", str(browser), "--cache", str(self.run_root / "npm-cache"),
                          "--ignore-scripts", "--no-audit", "--no-fund", "playwright@1.64.1", "lighthouse@12.8.2"],
                         timeout=600, evidence_name="feature-tree-browser-install.txt")
            env = self.env.copy()
            env.update(TREE_QA_NODE_MODULES=str(browser / "node_modules"), TREE_QA_CHROME=self.browser_executable or "",
                       TREE_QA_ARTIFACTS=str(export))
            self.command(["node", str(ROOT / "tests/qa/run-feature-tree-artifact-browser.mjs")], env=env,
                         timeout=900, evidence_name="feature-tree-artifact-browser.txt")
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
