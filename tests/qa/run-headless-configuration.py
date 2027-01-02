#!/usr/bin/env python3
"""Run the real Crico/Core/CDN configuration flow in the disposable Compose gate."""
import importlib.util
import os
import json
import re
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("compose_acceptance", ROOT / "tests/qa/run-compose-acceptance.py")
if spec is None or spec.loader is None:
    raise SystemExit("Cannot load the disposable Compose runner")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class HeadlessAcceptance(module.ComposeAcceptance):
    def __init__(self):
        profile = os.environ.get("TEST_CONFIGURATION_LOAD_PROFILE", "")
        self.upload_budget = os.environ.get("TEST_CONFIGURATION_UPLOAD_CONCURRENCY", "")
        if profile in ("diagnostic", "calibration", "peak", "endurance"):
            if not self.upload_budget.isascii() or not self.upload_budget.isdigit() or not 1 <= int(self.upload_budget) <= 1024:
                raise module.AcceptanceError("Product load requires explicit upload concurrency in 1..1024")
        super().__init__()
        topology = os.environ.get("TEST_CONFIGURATION_TOPOLOGY", "sqlite")
        shards = os.environ.get("TEST_CONFIGURATION_SHARDS", "")
        if topology not in ("sqlite", "postgres"):
            raise module.AcceptanceError("Invalid headless database topology")
        self.pg_layout = topology == "postgres"
        if self.pg_layout:
            if shards not in ("1", "2", "4", "8") or not os.environ.get("TEST_CONFIGURATION_LOAD_PROFILE"):
                raise module.AcceptanceError("PostgreSQL layout requires an explicit shard count and load profile")
            self.pg_count = int(shards)

    def pg_databases(self):
        names = module.shard_layout.database_names(self.run_id, self.pg_count)
        return [f"zubrium_qa_{self.run_id.replace('-', '_')}_s0", *names]

    def preflight(self):
        super().preflight()
        if os.environ.get("TEST_CONFIGURATION_LOAD_PROFILE") in ("diagnostic", "calibration", "peak", "endurance"):
            self.append("preflight-manifest.txt", f"headless_upload_concurrency={self.upload_budget}\n")
        if self.pg_layout:
            overlay = self.runner_temp / ("zubrium-headless-inventory-" + self.run_id + ".json")
            with overlay.open("x", encoding="utf-8") as out:
                out.write(self.command(["python3", "tests/go-overlay.py"]).stdout)
            try:
                self.command(["go", "test", "-count=1", "-overlay=" + str(overlay), "-tags=cdn_shard_layout_inventory",
                              "-run", "^TestQAShardLayoutInventory$", "./cmd/zubrium"],
                             cwd=self.workspace / "main", timeout=600, evidence_name="shard-inventory-check.txt")
            finally:
                overlay.unlink()
            self.record("product-shard-layout.json", json.dumps(module.shard_layout.layout(self.pg_count), indent=2) + "\n")
            self.append("preflight-manifest.txt", "headless_postgres_databases=" + ",".join(self.pg_databases()) + "\n")

    def provision_shard_databases(self):
        if not self.pg_layout:
            return super().provision_shard_databases()
        for name in self.pg_databases():
            if not re.fullmatch(r"[a-z0-9_]{1,63}", name):
                raise module.AcceptanceError("Invalid run-owned database name")
            exists = self.compose("exec", "-T", "obs-postgres", "psql", "-U", "obs_admin", "-d", "postgres", "-At",
                "-v", "ON_ERROR_STOP=1", "-c", f"SELECT count(*) FROM pg_database WHERE datname = '{name}'", timeout=60)
            if exists.stdout.strip() != "0":
                raise module.AcceptanceError("Run-owned database already exists")
            self.compose("exec", "-T", "obs-postgres", "psql", "-U", "obs_admin", "-d", "postgres", "-v", "ON_ERROR_STOP=1",
                         "-c", f'CREATE DATABASE "{name}" OWNER obs_migrator', timeout=60, evidence_name="shard-database-provision.txt")
        self.append("shard-database-provision.txt", "cleanup=run-owned PostgreSQL container with tmpfs\n")

    def prepare_atlas(self):
        # Copy the pinned Atlas binary from this run's product image; never start
        # the container or connect it to any service.
        name = f"{self.project}-atlas-copy"
        target = self.run_root / "qa-atlas"
        docker = ["docker", "--context", self.context]
        self.append("preflight-manifest.txt", f"atlas_copy_container={name}\natlas_binary={target}\n")
        if target.exists() or self.command(docker + ["container", "inspect", name], check=False).returncode == 0:
            raise module.AcceptanceError("Atlas copy resource already exists")
        try:
            self.command(docker + ["create", "--name", name, "--label", f"com.website-engine.qa.run={self.run_id}",
                                   self.product_image_id], evidence_name="atlas-copy.txt")
            self.command(docker + ["cp", f"{name}:/usr/local/bin/atlas", str(target)], evidence_name="atlas-copy.txt")
            target.chmod(0o755)
        finally:
            check = self.command(docker + ["container", "inspect", "--format",
                '{{index .Config.Labels "com.website-engine.qa.run"}}', name], check=False)
            if check.returncode == 0:
                if check.stdout.strip() != self.run_id:
                    self.cleanup_errors.append("Atlas copy container ownership mismatch; preserved")
                else:
                    self.command(docker + ["rm", "--force", name], check=False, evidence_name="atlas-copy-cleanup.txt")
            if self.command(docker + ["container", "inspect", name], check=False).returncode == 0:
                self.cleanup_errors.append("Atlas copy container remains")

    def prepare_browser(self):
        # The headless gate uses the Go HCL client. Browser checks have a
        # separate workflow and do not require the removed Admin harness.
        self.assert_disk(module.DISK_START_BYTES, "before starting headless Compose")

    def run_prerender_worker_acceptance(self):
        name = f"{self.project}-configuration-qa-runner"
        self.append("preflight-manifest.txt", f"configuration_qa_container={name} (one-off, run-scoped)\n"
                    "configuration_qa_resources=temporary SQLite, filesystem, loopback listeners and mTLS certificates inside helper; "
                    "Prerender uses the run-scoped executor and shared staging\n")
        command = r'''
            apk add --no-cache docker-cli python3 >/dev/null
            test "$TMPDIR" = /var/lib/zubrium/prerender
            test -n "$WEBSITE_QA_PRERENDER_IMAGE"
            tools=$(mktemp -d /tmp/zubrium-config-qa-XXXXXX)
            trap 'rm -rf "$tools"' EXIT
            GOBIN="$tools" GOWORK=off go install github.com/Zubrium/crico/cli/presentation/crico@v0.1.2
            python3 /workspace/tests/go-overlay.py > "$tools/overlay.json"
            export TEST_CRICO_BINARY="$tools/crico" TEST_CONFIGURATION_SANDBOX=1
            cd /workspace/main
            if [ "$TEST_CONFIGURATION_LOAD_PROFILE" = diagnostic ]; then
                GOWORK=off go mod download github.com/Zubrium/core/v3
                python3 /workspace/tests/qa/core-data-diagnostic-setup.py "$tools"
                python3 /workspace/tests/qa/router-upload-diagnostic-setup.py "$tools/overlay.json" "$tools/upload-diagnostic"
                export GOWORK="$tools/go.work"
                set +e
                go test -timeout 175m -p 2 -count=1 -v -tags full,configuration_acceptance \
                    -overlay="$tools/overlay.json" -o "$tools/composition.test" \
                    -cpuprofile="$tools/cpu.pprof" -mutexprofile="$tools/mutex.pprof" -mutexprofilefraction=10 \
                    -blockprofile="$tools/block.pprof" -blockprofilerate=1000000 \
                    ./internal/composition -run '^TestConfigurationCDNHeadless$'
                result=$?
                for profile in cpu mutex block; do
                    if [ -s "$tools/$profile.pprof" ]; then
                        echo "=== diagnostic $profile profile ==="
                        go tool pprof -top -nodecount=25 "$tools/composition.test" "$tools/$profile.pprof" || true
                    fi
                done
                exit "$result"
            fi
            pattern='^TestConfigurationCDNHeadless$'
            if [ -z "$TEST_CONFIGURATION_LOAD_PROFILE" ]; then
                pattern='^(TestConfigurationCDNHeadless|TestHeadlessBuildProcessCrashRecovery)$'
            fi
            go test -p 2 -count=1 -v -tags full,configuration_acceptance -overlay="$tools/overlay.json" \
                ./internal/composition -run "$pattern"
        '''
        profile = os.environ.get("TEST_CONFIGURATION_LOAD_PROFILE", "")
        if profile and profile not in ("smoke", "diagnostic", "calibration", "peak", "endurance"):
            raise module.AcceptanceError("Invalid headless product load profile")
        extra = ["-e", "TEST_CONFIGURATION_LOAD_PROFILE=" + profile] if profile else []
        if profile in ("diagnostic", "calibration", "peak", "endurance"):
            extra += ["-e", "TEST_CONFIGURATION_UPLOAD_CONCURRENCY=" + self.upload_budget]
        rate = os.environ.get("TEST_CONFIGURATION_LOAD_RATE", "")
        if profile in ("calibration", "peak", "endurance"):
            if not rate.isascii() or not rate.isdigit() or not 1 <= int(rate) <= 1200:
                raise module.AcceptanceError("Product load requires an explicit rate between 1 and 1200")
            extra += ["-e", "TEST_CONFIGURATION_LOAD_RATE=" + rate]
        elif rate:
            raise module.AcceptanceError("Rate is only valid for calibration, peak or endurance")
        shards = os.environ.get("TEST_CONFIGURATION_SHARDS", "")
        if shards:
            if not profile or shards not in ("1", "2", "4", "8"):
                raise module.AcceptanceError("Invalid headless shard layout")
            extra += ["-e", "TEST_CONFIGURATION_SHARDS=" + shards]
            if self.pg_layout:
                self.prepare_atlas()
                self.env["QA_DB_URL"] = ("postgres://obs_runtime:" + self.values["OBS_POSTGRES_RUNTIME_PASSWORD"] +
                    "@obs-postgres:5432/" + self.pg_databases()[0] + "?sslmode=disable")
                self.env["QA_MIGRATION_URL"] = ("postgres://obs_migrator:" + self.values["OBS_POSTGRES_MIGRATION_PASSWORD"] +
                    "@obs-postgres:5432/" + self.pg_databases()[0] + "?sslmode=disable")
                extra += ["-e", "QA_DB_URL", "-e", "QA_MIGRATION_URL", "-e", "TEST_CONFIGURATION_RUN_ID=" + self.run_id,
                          "-e", "TEST_CONFIGURATION_TOPOLOGY=postgres", "-e", "TEST_CONFIGURATION_ATLAS=/usr/local/bin/atlas",
                          "--volume", str(self.run_root / "qa-atlas") + ":/usr/local/bin/atlas:ro"]
            self.append("preflight-manifest.txt", f"headless_{'postgres' if self.pg_layout else 'sqlite'}_shards={shards} (one host)\n")
        if profile:
            self.append("preflight-manifest.txt", f"headless_product_load_profile={profile}\n")
            if rate:
                self.append("preflight-manifest.txt", f"headless_product_load_rate={rate}\n")
        command = command.replace("go test -p 2", "go test -timeout 175m -p 2")
        try:
            self.compose("run", "--rm", "--no-deps", "--name", name, *extra, "prerender-qa-runner",
                         "/bin/sh", "-ec", command, timeout=10800 if profile else 1200, evidence_name="headless-configuration.txt")
            self.append("headless-configuration.txt", "scenario=HCL-CRICO-CORE-CDN-ROUTER result=PASS denominator=1/1\n")
        finally:
            docker = ["docker", "--context", self.context]
            check = self.command(docker + ["container", "inspect", "--format",
                '{{index .Config.Labels "com.docker.compose.project"}}', name], check=False)
            if check.returncode == 0:
                if check.stdout.strip() != self.project:
                    self.cleanup_errors.append("Configuration helper project label mismatch; preserved")
                else:
                    self.command(docker + ["container", "rm", "--force", name], check=False,
                                 evidence_name="headless-helper-cleanup.txt")
            remaining = self.command(docker + ["container", "inspect", name], check=False).returncode == 0
            self.append("headless-helper-cleanup.txt", f"remaining={str(remaining).lower()}\n")
            if remaining:
                self.cleanup_errors.append("Configuration helper remains")

    def run_smoke(self, executor_id):
        self.phase = "headless-product-readiness"
        self.compose("up", "-d", "zubrium-obs", timeout=300, evidence_name="headless-product-start.txt")
        self.wait_service("zubrium-obs", "running", timeout=60)
        health, identity = self.wait_http("/healthz")
        ready, _ = self.wait_http("/readyz")
        module.validate_health_readiness(health, identity, ready, self.values["WEBSITE_QA_BUILD_IDENTITY"], "headless")
        outcomes = []
        for path in ("/healthz", "/readyz", "/api/admin/session", "/qa-unconfigured"):
            connection = module.HTTPConnection("127.0.0.1", 18081, timeout=5)
            try:
                connection.request("GET", path, headers={"Host": "qa.invalid"})
                response = connection.getresponse()
                response.read()
                if response.status != 404:
                    raise module.AcceptanceError(f"public Router exposed {path}: {response.status}")
                outcomes.append(f"{path}=404")
            finally:
                connection.close()
        self.router_smoke_passed = True
        self.record("headless-product-readiness.txt",
                    f"health={health} readiness={ready} build={identity}\n"
                    + "\n".join(outcomes) + "\npublic_isolation=PASS denominator=4/4\n")


if __name__ == "__main__":
    try:
        raise SystemExit(HeadlessAcceptance().run())
    except module.AcceptanceError as error:
        print(error, file=sys.stderr)
        raise SystemExit(1)
