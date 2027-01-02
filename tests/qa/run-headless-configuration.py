#!/usr/bin/env python3
"""Run the real Crico/Core/CDN configuration flow in the disposable Compose gate."""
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


class HeadlessAcceptance(module.ComposeAcceptance):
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
            go test -p 2 -count=1 -v -tags full,configuration_acceptance -overlay="$tools/overlay.json" \
                ./internal/composition -run '^TestConfigurationCDNHeadless$'
        '''
        profile = os.environ.get("TEST_CONFIGURATION_LOAD_PROFILE", "")
        if profile and profile not in ("smoke", "diagnostic", "peak", "endurance"):
            raise module.AcceptanceError("Invalid headless product load profile")
        extra = ["-e", "TEST_CONFIGURATION_LOAD_PROFILE=" + profile] if profile else []
        shards = os.environ.get("TEST_CONFIGURATION_SHARDS", "")
        if shards:
            if not profile or shards not in ("1", "2", "4", "8"):
                raise module.AcceptanceError("Invalid headless SQLite shard layout")
            extra += ["-e", "TEST_CONFIGURATION_SHARDS=" + shards]
            self.append("preflight-manifest.txt", f"headless_sqlite_shards={shards} (one filesystem)\n")
        if profile:
            self.append("preflight-manifest.txt", f"headless_product_load_profile={profile}\n")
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
