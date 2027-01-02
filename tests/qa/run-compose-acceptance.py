#!/usr/bin/env python3
"""Run the full Compose gate on one fresh GitHub-hosted Linux runner.

This runner is intentionally not reusable locally. The product stack uses a
run-scoped Compose project and a separate mTLS-enabled Docker-in-Docker
executor; the executor has no published host port and receives the same
absolute staging path as the application container.
"""

from __future__ import annotations

import base64
import errno
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import shlex
import socket
import subprocess
import sys
import time
import uuid
from typing import Any
from http.client import HTTPConnection
from web038_compose import run_web038
import product_shard_layout as shard_layout


ROOT = Path(__file__).resolve().parents[2]
STAGING_ROOT = Path("/var/lib/zubrium")
STAGING_CHILD = STAGING_ROOT / "prerender"
SANDBOX_PROBE_DIRECTORY = STAGING_CHILD / "qa-probe"
SANDBOX_PROBE_DIRECTORY_MODE = "0755"
SANDBOX_PLATFORM = "linux/amd64"
SANDBOX_CPUS = "1"
SANDBOX_MEMORY_LIMIT_BYTES = 536870912
SANDBOX_PIDS_LIMIT = 128
RUNNER_UBUNTU_VERSION = "22.04"
DISK_START_BYTES = 14 * 1024**3
DISK_FLOOR_BYTES = 4 * 1024**3
DIND_IMAGE = "docker:29.5.2-dind@sha256:6b9cd914eb9c6b342c040a49a27a5eb3804453bae6ecc90f7ff96133595a95e8"
MEDIA_IMAGE = "jrottenberg/ffmpeg@sha256:8ec1ee1f6a0fcd37c97725827b6b7832795c9596e3439b8da56d7700d61ae778"
MEDIA_STAGING = STAGING_ROOT / "media"
HOST_IMAGES = (
    DIND_IMAGE,
    "postgres:16-alpine",
    "motoserver/moto:latest",
    "amazon/aws-cli:latest",
    "openobserve/openobserve:v1.1.2@sha256:4a154849432f75c4fb024de32fe34163c02406c905dab22bf8d213d2e3386392",
    "otel/opentelemetry-collector-contrib:latest",
    "node:22.23.4-alpine3.24",
    "golang:1.26-alpine",
    "arigaio/atlas:1.3.0",
    "alpine:3.22",
)
PORTS = {
    15432: "PostgreSQL",
    15900: "Moto S3",
    15080: "OpenObserve",
    14318: "OTLP HTTP",
    14317: "OTLP gRPC",
    18080: "Admin HTTP",
    18081: "public Router HTTP",
}
SECRET_KEYS = (
    "OBS_POSTGRES_PASSWORD",
    "OBS_POSTGRES_MIGRATION_PASSWORD",
    "OBS_POSTGRES_RUNTIME_PASSWORD",
    "OBS_S3_ACCESS_KEY",
    "OBS_S3_SECRET_KEY",
    "OBS_ROUTER_CREDENTIAL",
    "OBS_FORMS_CREDENTIAL",
    "OBS_CONTENT_CREDENTIAL",
    "OBS_WEBSITE_CREDENTIAL",
    "OBS_BOOTSTRAP_SECRET",
    "OBS_OPENOBSERVE_PASSWORD",
    "OBS_OPENOBSERVE_AUTH",
)
SERVICE_CREDENTIAL_KEYS = (
    "OBS_ROUTER_CREDENTIAL",
    "OBS_FORMS_CREDENTIAL",
    "OBS_CONTENT_CREDENTIAL",
    "OBS_WEBSITE_CREDENTIAL",
)
SERVICE_NAMES = ("router", "forms", "content", "website")
PROVIDER_FIXTURE_STAGING = STAGING_ROOT / "feature-import"
CANONICAL_UUID = re.compile(r"^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")
CONTENT_LOCALE = re.compile(r"^[A-Za-z]{2,8}(?:-[A-Za-z0-9]{1,8})*$")


class AcceptanceError(RuntimeError):
    pass


def browser_ledger_counts(output: str, expected: set[str]) -> tuple[int, list[str]]:
    """Count independent passes, including the three UI-POL-013 subchecks."""
    from collections import Counter

    passed = Counter(re.findall(r"(?m)^\s*PASS ([A-Z0-9-]+)\s*$", output))
    required = {scenario: (3 if scenario == "UI-POL-013" else 1) for scenario in expected}
    missing = sorted(f"{scenario} ({passed[scenario]}/{count})" for scenario, count in required.items()
                     if passed[scenario] != count)
    return sum(min(passed[scenario], count) for scenario, count in required.items()), missing


def loopback_port_is_listening(port: int) -> bool:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as probe:
        probe.settimeout(0.5)
        try:
            result = probe.connect_ex(("127.0.0.1", port))
        except OSError:
            return True
    return result != errno.ECONNREFUSED


def inject_provider_config(
    source: str,
    file_set_id: str,
    staging_directory: str,
    bindings: list[dict[str, str]] | None = None,
) -> str:
    """Insert explicit run-owned feature-import and optional publication config."""
    if not isinstance(file_set_id, str) or not CANONICAL_UUID.fullmatch(file_set_id):
        raise AcceptanceError("provider feature import requires a canonical UUID FileSet")
    expected_staging = str(PROVIDER_FIXTURE_STAGING)
    if staging_directory != expected_staging or not Path(staging_directory).is_absolute():
        raise AcceptanceError("provider feature import requires its exact run-owned staging path")
    if re.search(r"(?m)^(?:feature_import|publication):", source):
        raise AcceptanceError("base config already contains feature_import or publication")
    http_matches = list(re.finditer(r"(?m)^http:\s*$", source))
    if len(http_matches) != 1:
        raise AcceptanceError("base config must contain exactly one top-level http section")

    lines = [
        "feature_import:",
        f"  target_file_set_id: {file_set_id}",
        "  output_groups:",
        "    - features",
        f"  staging_directory: {staging_directory}",
        "  service_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL",
        "  max_archive_bytes: 1048576",
        "  max_entries: 16",
        "  max_entry_bytes: 65536",
        "  max_expanded_bytes: 262144",
        "  max_compression_ratio: 100",
    ]
    if bindings is not None:
        if not isinstance(bindings, list) or not 1 <= len(bindings) <= 256:
            raise AcceptanceError("provider publication requires between 1 and 256 exact targets")
        seen: set[tuple[str, str]] = set()
        lines.extend(["publication:", "  bindings:"])
        for binding in bindings:
            if not isinstance(binding, dict) or set(binding) != {"route_id", "page_snapshot_id", "locale"}:
                raise AcceptanceError("provider publication binding has an invalid shape")
            route_id = binding["route_id"]
            snapshot_id = binding["page_snapshot_id"]
            locale = binding["locale"]
            if not isinstance(route_id, str) or not CANONICAL_UUID.fullmatch(route_id) or not isinstance(snapshot_id, str) or not CANONICAL_UUID.fullmatch(snapshot_id):
                raise AcceptanceError("provider publication targets require canonical UUID route/page snapshot identities")
            if not isinstance(locale, str) or not CONTENT_LOCALE.fullmatch(locale):
                raise AcceptanceError("provider publication targets require a valid explicit locale")
            target = (route_id, locale)
            if target in seen:
                raise AcceptanceError("duplicate publication target for provider QA")
            seen.add(target)
            lines.extend(
                [
                    f"    - route_id: {route_id}",
                    f"      page_snapshot_id: {snapshot_id}",
                    f"      locale: {locale}",
                ]
            )
        lines.extend(
            [
                "  website_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL",
                "  build_timeout: 10m",
                "  poll_interval: 1s",
            ]
        )
    marker = http_matches[0].start()
    block = "\n".join(lines) + "\n\n"
    return source[:marker] + block + source[marker:]


def inject_browser_config(source: str, state: dict[str, Any]) -> str:
    """Configure only the exact page and routes created by this browser run."""
    page_id = state.get("pageID")
    snapshot_id = state.get("snapshotID")
    routes = state.get("routes")
    locales = state.get("locales")
    if not isinstance(page_id, str) or not CANONICAL_UUID.fullmatch(page_id) or not isinstance(snapshot_id, str) or not CANONICAL_UUID.fullmatch(snapshot_id):
        raise AcceptanceError("browser fixture requires canonical page and snapshot IDs")
    if not isinstance(routes, list) or not routes or not isinstance(locales, list) or not locales:
        raise AcceptanceError("browser fixture requires explicit routes and locales")
    route_ids = [route.get("id") for route in routes if isinstance(route, dict)]
    if len(route_ids) != len(routes) or any(
        not isinstance(value, str) or not CANONICAL_UUID.fullmatch(value) for value in route_ids
    ) or len(set(route_ids)) != len(route_ids):
        raise AcceptanceError("browser fixture requires unique canonical route IDs")
    bindings = [
        {"route_id": route, "page_snapshot_id": snapshot_id, "locale": locale}
        for route in route_ids for locale in locales
    ]
    result = inject_provider_config(source, state["fileSetID"], str(PROVIDER_FIXTURE_STAGING), bindings)
    if re.search(r"(?m)^retirement:", result):
        raise AcceptanceError("base configuration already contains retirement")
    lines = ["retirement:", "  website_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL", "  bindings:",
             f"    - page_id: {page_id}", "      route_ids:"]
    lines.extend(f"        - {route}" for route in route_ids)
    marker = result.index("\nhttp:\n") + 1
    return result[:marker] + "\n".join(lines) + "\n" + result[marker:]


def disk_free(path: Path = Path("/")) -> int:
    stats = os.statvfs(path)
    return stats.f_bavail * stats.f_frsize


def parse_os_release_version(contents: str) -> str:
    for line in contents.splitlines():
        key, separator, value = line.partition("=")
        if key == "VERSION_ID" and separator:
            return value.strip().strip("\"'")
    return ""


def archive_diagnostics(output: str) -> list[str]:
    # Go's default slog and TextHandler use different message formats.
    pattern = re.compile(
        r'(?:WARN |level=WARN msg=")(?:archive (?:import|task dispatch)|media reconciliation) failed"? '
        r'stage=(media_(?:config|load|prepared|start|workflow|root|resolve|reload|child|stat|publish)|'
        r'dispatch|decode|load_progress|read_source|inspect|manifest|import_entries|target_set|'
        r'source_membership|write_output|save_progress|verify_progress|remove_membership|delete_source|complete_progress) '
        r'reason=(cancelled|deadline|not_found|conflict|forbidden|invalid_record|limit|record_unavailable|'
        r'failed|overloaded|unregistered|invalid_payload)(?:\s|$)'
    )
    return [f"stage={match[1]} reason={match[2]}" for match in pattern.finditer(output)]


def make_openobserve_password() -> str:
    return secrets.token_hex(16) + "Aa1!"


def compose_build_identity(run_id: str, checkout_sha: str) -> str:
    if not re.fullmatch(r"r255-compose-[0-9]+-[0-9]+", run_id) or not re.fullmatch(r"[0-9a-f]{40}", checkout_sha):
        raise AcceptanceError("Compose build identity requires this run ID and its full Git commit")
    return f"{run_id}-{checkout_sha[:12]}"


def validate_health_readiness(
    health_status: int,
    health_identity: str,
    ready_status: int,
    expected_identity: str,
    phase: str,
) -> None:
    if health_status != 204:
        raise AcceptanceError(f"{phase} Admin health check did not return 204: {health_status}")
    if health_identity != expected_identity:
        raise AcceptanceError(f"{phase} /healthz build identity mismatch: {health_identity or 'missing'}")
    if ready_status != 204:
        raise AcceptanceError(f"{phase} readiness check did not return 204: {ready_status}")


def bootstrap_service_credentials(values: dict[str, str]) -> dict[str, str]:
    """Use the one-time bootstrap identity only to provision dedicated services."""
    bootstrap = values.get("OBS_BOOTSTRAP_SECRET", "")
    if len(bootstrap) < 32 or len(bootstrap) > 512 or bootstrap.strip() != bootstrap or "\x00" in bootstrap:
        raise AcceptanceError("Compose bootstrap identity is not a valid Core credential")
    result = dict(values)
    for key in SERVICE_CREDENTIAL_KEYS:
        if key not in result:
            raise AcceptanceError("Compose service credential configuration is incomplete")
        result[key] = bootstrap
    return result


def with_provisioned_service_credentials(
    values: dict[str, str], services: dict[str, dict[str, str]],
) -> dict[str, str]:
    """Bind only verified, unique API-issued principals to the final Compose run."""
    if set(services) != set(SERVICE_NAMES):
        raise AcceptanceError("Core did not provision exactly the configured Router, Forms, Content and Website identities")
    bootstrap = values.get("OBS_BOOTSTRAP_SECRET", "")
    credentials: list[str] = []
    principal_ids: list[str] = []
    result = dict(values)
    key_by_name = dict(zip(SERVICE_NAMES, SERVICE_CREDENTIAL_KEYS, strict=True))
    for name in SERVICE_NAMES:
        service = services[name]
        credential = service.get("credential") if isinstance(service, dict) else None
        principal_id = service.get("id") if isinstance(service, dict) else None
        if not isinstance(principal_id, str) or not re.fullmatch(
            r"[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}", principal_id
        ):
            raise AcceptanceError(f"Core returned an invalid {name} service principal identity")
        principal_ids.append(principal_id)
        if not isinstance(credential, str) or not 32 <= len(credential) <= 512 or credential.strip() != credential or any(
            char in credential for char in "\x00\r\n"
        ):
            raise AcceptanceError(f"Core returned an invalid {name} service credential")
        credentials.append(credential)
        result[key_by_name[name]] = credential
    if len(set(principal_ids)) != len(SERVICE_NAMES):
        raise AcceptanceError("Core service principals must be distinct")
    if bootstrap in credentials or len(set(credentials)) != len(SERVICE_NAMES):
        raise AcceptanceError("Core service credentials must be distinct from bootstrap and each other")
    return result


def staging_cleanup_script(expected_root: Path = STAGING_ROOT) -> str:
    expected = json.dumps(str(expected_root))
    return (
        "import pathlib,shutil,sys; "
        f"expected=pathlib.Path({expected}); "
        "p=pathlib.Path(sys.argv[1]); m=p/'.website-engine-qa-run'; "
        "assert p==expected and not p.is_symlink() and p.is_dir(), 'staging path is unsafe'; "
        "assert m.is_file() and not m.is_symlink(), 'staging run sentinel is missing or unsafe'; "
        "assert m.read_text(encoding='utf-8').strip()==sys.argv[2], 'staging run sentinel does not match'; "
        "shutil.rmtree(p)"
    )


def sandbox_probe_args(image_id: str, container_name: str) -> list[str]:
    return [
        "/usr/bin/docker",
        "--host=tcp://sandbox-executor:2376",
        "--tlsverify",
        "--tlscacert=/run/secrets/zubrium-sandbox/ca.pem",
        "--tlscert=/run/secrets/zubrium-sandbox/client.pem",
        "--tlskey=/run/secrets/zubrium-sandbox/client-key.pem",
        "run",
        "--rm",
        "--name",
        container_name,
        "--platform",
        SANDBOX_PLATFORM,
        "--pull",
        "never",
        "--init",
        "--network",
        "none",
        "--read-only",
        "--tmpfs",
        "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
        "--cap-drop",
        "ALL",
        "--security-opt",
        "no-new-privileges:true",
        "--security-opt",
        f"seccomp={SANDBOX_PROBE_DIRECTORY}/seccomp.json",
        "--cpus",
        SANDBOX_CPUS,
        "--memory",
        str(SANDBOX_MEMORY_LIMIT_BYTES),
        "--memory-swap",
        str(SANDBOX_MEMORY_LIMIT_BYTES),
        "--pids-limit",
        str(SANDBOX_PIDS_LIMIT),
        "--env",
        "HOME=/tmp",
        "--env",
        "TZ=UTC",
        "--mount",
        f"type=bind,src={SANDBOX_PROBE_DIRECTORY},dst=/input,readonly",
        "--user",
        "pwuser",
        "--entrypoint",
        "/usr/bin/node",
        image_id,
        "/input/runner.mjs",
        "probe",
    ]


def sandbox_mount_probe_args(image_id: str, container_name: str) -> list[str]:
    args = sandbox_probe_args(image_id, container_name)
    args[args.index("--entrypoint") + 1] = "/bin/sh"
    args[-2:] = [
        "-c",
        "set -eu; id; /usr/bin/stat -c '%u:%g %a %n' /input /input/runner.mjs /input/seccomp.json",
    ]
    return args


def sandbox_probe_cleanup_script(container_names: tuple[str, ...]) -> str:
    commands: list[str] = []
    docker = [
        "/usr/bin/docker",
        "--host=tcp://sandbox-executor:2376",
        "--tlsverify",
        "--tlscacert=/run/secrets/zubrium-sandbox/ca.pem",
        "--tlscert=/run/secrets/zubrium-sandbox/client.pem",
        "--tlskey=/run/secrets/zubrium-sandbox/client-key.pem",
    ]
    for name in container_names:
        if not re.fullmatch(r"[a-z0-9][a-z0-9_.-]*", name):
            raise AcceptanceError("refusing an invalid run-scoped sandbox container name")
        inspect = shlex.join(docker + ["ps", "-aq", "--filter", f"name=^/{name}$"])
        remove = shlex.join(docker + ["rm", "--force"]) + ' "$id"'
        message = shlex.quote(f"no residual {name}\n")
        commands.append(
            f"id=$({inspect}); if [ -n \"$id\" ]; then {remove}; else printf {message}; fi"
        )
    if not commands:
        raise AcceptanceError("sandbox cleanup requires at least one exact container name")
    return "set -eu; " + "; ".join(commands)


class ComposeAcceptance:
    def __init__(self) -> None:
        run = os.environ.get("GITHUB_RUN_ID", "")
        attempt = os.environ.get("GITHUB_RUN_ATTEMPT", "")
        if not re.fullmatch(r"[0-9]+", run) or not re.fullmatch(r"[0-9]+", attempt):
            raise AcceptanceError("GITHUB_RUN_ID and GITHUB_RUN_ATTEMPT are required")
        self.run_id = f"r255-compose-{run}-{attempt}"
        self.project = f"website-obs-r255-{run}-{attempt}"
        if len(self.project) > 48:
            raise AcceptanceError("run-scoped Compose project name exceeds the accepted limit")

        self.workspace = Path(os.environ.get("GITHUB_WORKSPACE", "")).resolve()
        self.runner_temp = Path(os.environ.get("RUNNER_TEMP", "")).resolve()
        if not self.workspace.is_dir() or not (self.workspace / "go.work").is_file():
            raise AcceptanceError("GITHUB_WORKSPACE does not contain this Website Engine checkout")
        if not self.runner_temp.is_dir():
            raise AcceptanceError("RUNNER_TEMP is not an existing directory")

        self.evidence = self.workspace / "output" / "e2e" / self.run_id
        self.run_root = self.runner_temp / f"website-engine-{self.run_id}"
        self.docker_config = self.run_root / "docker-config"
        self.executor_certs = self.run_root / "executor-certs"
        self.client_tls = self.run_root / "client-tls"
        self.e2e_dir = self.run_root / "e2e"
        self.config_file = self.run_root / "config.yaml"
        self.env_file = self.run_root / "compose.env"
        self.override_file = self.run_root / "compose.override.yaml"
        self.context = f"website-qa-r255-{run}-{attempt}"
        self.product_image = f"website-engine-qa/zubrium-full:{run}-{attempt}"
        self.browser_executable = shutil.which("google-chrome") or shutil.which("google-chrome-stable")
        self.checkout_sha = ""
        self.secrets: list[str] = []
        self.values: dict[str, str] = {}
        self.image_inventory: dict[str, str | None] = {}
        self.base_config_text = ""
        self.phase = "preflight"
        self.task_root_created = False
        self.context_created = False
        self.staging_created = False
        self.compose_definition_ready = False
        self.compose_resources_started = False
        self.image_id = ""
        self.product_image_id = ""
        self.failure: str | None = None
        self.router_smoke_passed = False
        self.provider_browser_passed = False
        self.full_browser_passed = False
        self.web038_passed = False
        self.full_browser = os.environ.get("WEBSITE_QA_FULL_BROWSER") == "1"
        raw_shards = os.environ.get("WEBSITE_QA_CAPACITY_SHARDS", "")
        if raw_shards and (raw_shards not in ("1", "2", "4", "8") or not self.full_browser or not os.environ.get("WEBSITE_QA_CAPACITY_RPS")):
            raise AcceptanceError("shard layouts require an explicit product capacity run")
        self.shard_count = int(raw_shards) if raw_shards else None
        self.cleanup_errors: list[str] = []
        self.env = os.environ.copy()

    def redact(self, text: str) -> str:
        for secret in sorted(self.secrets, key=len, reverse=True):
            if secret:
                text = text.replace(secret, "[redacted]")
        return text

    def record(self, name: str, text: str) -> None:
        self.evidence.mkdir(parents=True, exist_ok=True)
        (self.evidence / name).write_text(self.redact(text), encoding="utf-8")

    def append(self, name: str, text: str) -> None:
        self.evidence.mkdir(parents=True, exist_ok=True)
        target = self.evidence / name
        with target.open("a", encoding="utf-8") as output:
            output.write(self.redact(text))

    def command(
        self,
        args: list[str],
        *,
        env: dict[str, str] | None = None,
        cwd: Path | None = None,
        timeout: int = 180,
        evidence_name: str | None = None,
        check: bool = True,
    ) -> subprocess.CompletedProcess[str]:
        try:
            result = subprocess.run(
                args,
                cwd=cwd or ROOT,
                env=env or self.env,
                text=True,
                stdout=subprocess.PIPE,
                stderr=subprocess.STDOUT,
                timeout=timeout,
                check=False,
            )
        except subprocess.TimeoutExpired as error:
            output = error.stdout or ""
            if isinstance(output, bytes):
                output = output.decode("utf-8", errors="replace")
            result = subprocess.CompletedProcess(args, 124, f"{output}\ncommand timed out after {timeout}s\n")
        rendered = f"$ {shlex.join(args)}\n{self.redact(result.stdout)}\nexit_code={result.returncode}\n"
        if evidence_name:
            self.append(evidence_name, rendered)
        if check and result.returncode != 0:
            raise AcceptanceError(
                f"command failed ({result.returncode}): {shlex.join(args)}\n"
                f"{self.redact(result.stdout)[-5000:]}"
            )
        return result

    def compose(self, *args: str, **kwargs: Any) -> subprocess.CompletedProcess[str]:
        return self.command(
            [
                "docker",
                "compose",
                "--parallel",
                "1",
                "--project-name",
                self.project,
                "--project-directory",
                str(self.workspace),
                "--env-file",
                str(self.env_file),
                "--file",
                str(self.workspace / "compose.yaml"),
                "--file",
                str(self.override_file),
                "--profile",
                "observability",
                *args,
            ],
            **kwargs,
        )

    def assert_disk(self, minimum: int, phase: str) -> None:
        free = disk_free()
        gib = free / 1024**3
        self.append("disk-checks.txt", f"phase={phase} free_bytes={free} free_gib={gib:.2f} minimum_bytes={minimum}\n")
        if free < minimum:
            raise AcceptanceError(f"disk preflight failed at {phase}: {gib:.2f} GiB free")

    def ensure_port_free(self, port: int) -> None:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as listener:
            try:
                listener.bind(("127.0.0.1", port))
            except OSError as error:
                raise AcceptanceError(f"loopback port {port} ({PORTS[port]}) is already in use: {error}") from error

    def manifest(self) -> str:
        return "\n".join(
            [
                f"run_id={self.run_id}",
                f"browser_mode={'full' if self.full_browser else 'provider'}",
                f"github_run_url={os.environ.get('GITHUB_SERVER_URL', 'https://github.com')}/{os.environ.get('GITHUB_REPOSITORY', '')}/actions/runs/{os.environ.get('GITHUB_RUN_ID', '')}",
                f"checkout={self.workspace}",
                f"checkout_sha={self.checkout_sha or 'not-yet-verified'}",
                f"build_identity={compose_build_identity(self.run_id, self.checkout_sha) if self.checkout_sha else 'not-yet-verified'}",
                f"runner_name={os.environ.get('RUNNER_NAME', 'not-exposed')}",
                f"runner_os={os.environ.get('RUNNER_OS', 'not-exposed')}",
                f"runner_arch={os.environ.get('RUNNER_ARCH', 'not-exposed')}",
                f"runner_image=GitHub-hosted ubuntu-{RUNNER_UBUNTU_VERSION} ephemeral job VM; provider VM ID is not exposed to the job",
                f"runner_temp={self.runner_temp}",
                f"task_root={self.run_root}",
                f"task_docker_config={self.docker_config}",
                f"temporary_files={self.docker_config / 'config.json'},{self.env_file},{self.config_file},{self.override_file},{self.run_root / 'feature-provider-state.json'}",
                f"private_github_app_key={self.run_root / 'qa-github-app.pem'} (mode 0400, run-owned)\n"
                f"private_service_identity_state={self.run_root / 'service-identities.json'} (mode 0600; generated credentials; removed with this run root)",
                f"temporary_directories={self.executor_certs},{self.client_tls},{self.e2e_dir},{self.run_root / 'npm-cache'},{self.run_root / 'playwright-browsers'},{self.e2e_dir / 'node_modules'}",
                f"executor_tls_files={self.executor_certs / 'server/cert.pem'},{self.executor_certs / 'server/key.pem'},{self.executor_certs / 'client/ca.pem'},{self.executor_certs / 'client/cert.pem'},{self.executor_certs / 'client/key.pem'}",
                f"client_tls_files={self.client_tls / 'ca.pem'},{self.client_tls / 'client.pem'},{self.client_tls / 'client-key.pem'}",
                f"docker_context={self.context}",
                f"compose_project={self.project}",
                "compose_parallel_limit=1",
                f"compose_file={self.workspace / 'compose.yaml'} plus {self.override_file}",
                f"compose_containers={','.join(self.project + '-' + service + '-1' for service in ('obs-postgres','obs-minio','obs-minio-init','openobserve','otel-collector','zubrium-obs','sandbox-executor'))}",
                f"prerender_qa_runner={self.project}-prerender-qa-runner (one-off Compose run with --rm)",
                "prerender_qa_runner_image=golang:1.26-alpine (run helper; installed docker-cli/python3 exist only in the removed helper container)",
                "prerender_qa_runner_network=private Compose network only; no host ports",
                f"prerender_qa_runner_staging={STAGING_ROOT} (same host/container path mounted read-write into sandbox executor and test runner)",
                f"prerender_qa_runner_tls={self.client_tls} mounted read-only at /run/secrets/zubrium-sandbox",
                f"compose_config_check_container={self.project}-config-check (one-off, --rm)",
                f"compose_probe_helper_container={self.project}-sandbox-probe (one-off, --rm)",
                f"compose_probe_cleanup_container={self.project}-sandbox-probe-cleanup (one-off, --rm)",
                f"prerender_mount_probe_container=zubrium-prerender-qa-mount-probe-{os.environ.get('GITHUB_RUN_ID', '')}-{os.environ.get('GITHUB_RUN_ATTEMPT', '')} (--rm)",
                f"prerender_probe_container=zubrium-prerender-qa-probe-{os.environ.get('GITHUB_RUN_ID', '')}-{os.environ.get('GITHUB_RUN_ATTEMPT', '')} (--rm)",
                f"compose_network={self.project}_default",
                f"compose_named_volumes={self.project}_openobserve-data,{self.project}_sandbox-executor-data",
                "postgres_database=zubrium_obs (service tmpfs only)",
                "product_shard_layout=" + (json.dumps(shard_layout.layout(self.shard_count), sort_keys=True) if self.shard_count else "single-unsharded"),
                "additional_postgres_databases=" + (",".join(shard_layout.database_names(self.run_id, self.shard_count)) if self.shard_count else "none"),
                f"shard_inventory_overlay={self.runner_temp / ('zubrium-shard-inventory-' + self.run_id + '.json') if self.shard_count else 'none'}",
                "s3_bucket=zubrium-private (Moto in-memory only)",
                f"host_staging={STAGING_ROOT} (must be absent before run)",
                f"container_staging={STAGING_ROOT} (app and executor bind source are identical)",
                f"prerender_staging={STAGING_CHILD}",
                f"feature_import_staging={PROVIDER_FIXTURE_STAGING} (same run-owned root, UID/GID 1000 mode 0700)",
                f"media_staging={MEDIA_STAGING if self.full_browser else 'disabled'}",
                f"media_executor_image={MEDIA_IMAGE if self.full_browser else 'disabled'} (pulled only in isolated executor)",
                f"prerender_probe_directory={SANDBOX_PROBE_DIRECTORY} mode={SANDBOX_PROBE_DIRECTORY_MODE} (contains checkout runner.mjs and seccomp.json only)",
                f"staging_run_sentinel={STAGING_ROOT / '.website-engine-qa-run'}",
                f"executor_tls_material={self.executor_certs} and {self.client_tls} (private run-only paths)",
                f"config_file={self.config_file}",
                f"credentials_file={self.env_file} (random, mode 0600; never uploaded)",
                f"preflight_evidence={self.evidence / 'preflight-manifest.txt'}",
                f"evidence_directory={self.evidence} (retained; allowlisted files only)",
                f"sandbox_executor_image={DIND_IMAGE}",
                f"host_images={','.join(HOST_IMAGES)}",
                f"product_image={self.product_image} (built from this checkout main/Dockerfile)",
                f"prerender_image_tag=website-engine-prerender:{self.run_id} (local immutable image ID, built inside the isolated mTLS executor)",
                "public_router_listener=127.0.0.1:18081 -> zubrium-obs:8081 (exactly one)",
                "admin_listener=127.0.0.1:18080 -> zubrium-obs:8080",
                "loopback_ports=" + ",".join(f"{port}:{label}" for port, label in PORTS.items()),
                "executor_listener=tcp://sandbox-executor:2376 on the private Compose network only; no host port mapping",
                "cleanup_scope=only this Compose project, its exact networks and volumes, the unique image tags, the unique Docker context/config, this run root, and the staging path created after an absence check",
                "persistent resources=none; PostgreSQL data is tmpfs, Moto object state is in-memory, named volumes are run-scoped and removed",
                "",
            ]
        )

    def preflight(self) -> None:
        if os.environ.get("GITHUB_ACTIONS") != "true":
            raise AcceptanceError("refusing to run destructive Compose QA outside a fresh GitHub-hosted Actions VM")
        if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
            raise AcceptanceError("refusing to run destructive Compose QA on a self-hosted runner")
        if os.environ.get("RUNNER_OS") != "Linux" or os.environ.get("RUNNER_ARCH") != "X64":
            raise AcceptanceError(f"this isolated executor recipe requires the ubuntu-{RUNNER_UBUNTU_VERSION} x64 hosted runner")
        release_version = parse_os_release_version(Path("/etc/os-release").read_text(encoding="utf-8"))
        if release_version != RUNNER_UBUNTU_VERSION:
            raise AcceptanceError(f"runner OS must be Ubuntu {RUNNER_UBUNTU_VERSION}, got {release_version or 'unknown'}")
        if self.workspace.resolve() != ROOT.resolve():
            raise AcceptanceError("the runtime checkout differs from the script checkout")
        if not (self.workspace / "compose.yaml").is_file() or not (self.workspace / "main/Dockerfile").is_file():
            raise AcceptanceError("checkout is missing its product Compose or Dockerfile")

        self.evidence.parent.mkdir(parents=True, exist_ok=True)
        if self.evidence.exists():
            raise AcceptanceError(f"evidence path already exists: {self.evidence}")
        self.evidence.mkdir(mode=0o700)
        self.checkout_sha = self.command(["git", "rev-parse", "HEAD"]).stdout.strip()
        expected_sha = os.environ.get("GITHUB_SHA", "")
        if expected_sha and self.checkout_sha != expected_sha:
            raise AcceptanceError(f"checkout SHA {self.checkout_sha} does not match workflow SHA {expected_sha}")
        self.record("preflight-manifest.txt", self.manifest())
        if self.shard_count:
            overlay = self.runner_temp / ("zubrium-shard-inventory-" + self.run_id + ".json")
            with overlay.open("x", encoding="utf-8") as out:
                out.write(self.command(["python3", "tests/go-overlay.py"]).stdout)
            try:
                self.command(["go", "test", "-count=1", "-overlay=" + str(overlay), "-tags=cdn_shard_layout_inventory", "-run", "^TestQAShardLayoutInventory$", "./cmd/zubrium"], cwd=self.workspace / "main", timeout=600, evidence_name="shard-inventory-check.txt")
            finally:
                overlay.unlink()
            self.record("product-shard-layout.json", json.dumps(shard_layout.layout(self.shard_count), indent=2) + "\n")

        cgroup_type = self.command(["stat", "-fc", "%T", "/sys/fs/cgroup"], evidence_name="sandbox-host-capabilities.txt").stdout.strip()
        if cgroup_type != "cgroup2fs":
            raise AcceptanceError(f"Prerender requires cgroup v2; runner reports {cgroup_type or 'unknown'}")
        self.command(
            ["unshare", "--user", "--map-root-user", "true"],
            evidence_name="sandbox-host-capabilities.txt",
        )
        userns_policy = Path("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
        policy_value = userns_policy.read_text(encoding="utf-8").strip() if userns_policy.is_file() else "not exposed by kernel"
        self.append("sandbox-host-capabilities.txt", f"apparmor_restrict_unprivileged_userns={policy_value}\nuserns_preflight=PASS\n")

        self.assert_disk(DISK_START_BYTES, "initial runner preflight before temporary or Docker resources")
        if self.run_root.exists() or self.run_root.is_symlink():
            raise AcceptanceError(f"run-specific temporary path already exists: {self.run_root}")
        if STAGING_ROOT.exists() or STAGING_ROOT.is_symlink():
            raise AcceptanceError("/var/lib/zubrium already exists on the supposedly fresh hosted runner")
        if not self.browser_executable:
            raise AcceptanceError("Google Chrome is not installed on this runner image; stopping before resource creation")
        for port in PORTS:
            self.ensure_port_free(port)

        default_docker_config = Path(os.environ.get("DOCKER_CONFIG", Path.home() / ".docker"))
        inspect = subprocess.run(
            ["docker", "--config", str(default_docker_config), "context", "inspect", self.context],
            text=True,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            check=False,
        )
        if inspect.returncode == 0:
            raise AcceptanceError(f"run-specific Docker context already exists: {self.context}")

        self.append(
            "preflight-manifest.txt",
            f"preflight=PASS\ninitial_free_bytes={disk_free()}\nchrome_executable={self.browser_executable}\n",
        )

    def create_private_inputs(self) -> None:
        self.run_root.mkdir(mode=0o700)
        self.task_root_created = True
        (self.run_root / ".run-id").write_text(self.run_id + "\n", encoding="utf-8")
        (self.run_root / ".run-id").chmod(0o600)
        for path in (self.docker_config, self.executor_certs, self.client_tls):
            path.mkdir(mode=0o700)
        (self.docker_config / "config.json").write_text('{"auths":{}}\n', encoding="utf-8")
        (self.docker_config / "config.json").chmod(0o600)

        key = self.run_root / "qa-github-app.pem"
        self.command(["openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048", "-out", str(key)], timeout=60)
        key.chmod(0o400)
        self.command(["sudo", "chown", "1000:1000", str(key)])

        self.values = {
            "OBS_POSTGRES_USER": "obs_admin",
            "OBS_POSTGRES_DB": "zubrium_obs",
            "OBS_POSTGRES_PASSWORD": secrets.token_hex(32),
            "OBS_POSTGRES_MIGRATION_PASSWORD": secrets.token_hex(32),
            "OBS_POSTGRES_RUNTIME_PASSWORD": secrets.token_hex(32),
            "OBS_S3_ACCESS_KEY": "QA" + secrets.token_hex(12),
            "OBS_S3_SECRET_KEY": secrets.token_hex(32),
            "OBS_ROUTER_CREDENTIAL": secrets.token_hex(32),
            "OBS_FORMS_CREDENTIAL": secrets.token_hex(32),
            "OBS_CONTENT_CREDENTIAL": secrets.token_hex(32),
            "OBS_WEBSITE_CREDENTIAL": secrets.token_hex(32),
            "OBS_BOOTSTRAP_SECRET": secrets.token_hex(32),
            "OBS_OPENOBSERVE_EMAIL": "qa-r255@example.invalid",
            "OBS_OPENOBSERVE_PASSWORD": make_openobserve_password(),
            "OBS_OPENOBSERVE_AUTH": "",
            "ZUBRIUM_SANDBOX_STAGING_HOST_DIRECTORY": str(STAGING_ROOT),
            "ZUBRIUM_SANDBOX_TLS_HOST_DIRECTORY": str(self.client_tls),
            "ZUBRIUM_CONFIG_HOST_FILE": str(self.config_file),
            "GITHUB_WORKSPACE_HOST_DIRECTORY": str(self.workspace),
            "RUNNER_TEMP_ROOT": str(self.run_root),
            "WEBSITE_QA_RUN_ID": self.run_id,
            "WEBSITE_QA_BUILD_IDENTITY": compose_build_identity(self.run_id, self.checkout_sha),
            "WEBSITE_QA_PRERENDER_IMAGE": "sha256:" + "0" * 64,
            "COMPOSE_PROJECT_NAME": self.project,
            "SANDBOX_EXECUTOR_IMAGE": DIND_IMAGE,
            "ZUBRIUM_QA_IMAGE": self.product_image,
        }
        self.values = bootstrap_service_credentials(self.values)
        self.values["OBS_OPENOBSERVE_AUTH"] = base64.b64encode(
            f"{self.values['OBS_OPENOBSERVE_EMAIL']}:{self.values['OBS_OPENOBSERVE_PASSWORD']}".encode()
        ).decode("ascii")
        self.secrets = [self.values[key] for key in SECRET_KEYS]
        self.env_file.write_text(
            "".join(f"{key}={value}\n" for key, value in self.values.items()), encoding="utf-8"
        )
        self.env_file.chmod(0o600)

        self.write_override()
        self.write_config("sha256:" + "0" * 64)

        self.env["DOCKER_CONFIG"] = str(self.docker_config)
        self.env["COMPOSE_PROJECT_NAME"] = self.project
        self.env["WEBSITE_QA_PRERENDER_IMAGE"] = self.values["WEBSITE_QA_PRERENDER_IMAGE"]
        context_host = "unix:///var/run/docker.sock"
        context_env = self.env.copy()
        context_env.pop("DOCKER_CONTEXT", None)
        self.command(
            ["docker", "context", "create", self.context, "--docker", f"host={context_host}"],
            env=context_env,
            evidence_name="docker-context.txt",
        )
        self.context_created = True
        self.env["DOCKER_CONTEXT"] = self.context
        self.command(["docker", "--context", self.context, "info", "--format", "{{json .}}"], evidence_name="docker-engine-info.json")

        existing_containers = self.command(
            ["docker", "--context", self.context, "ps", "--all", "--quiet", "--filter", f"label=com.docker.compose.project={self.project}"],
            check=False,
        ).stdout.split()
        existing_network = self.command(
            ["docker", "--context", self.context, "network", "inspect", f"{self.project}_default"],
            check=False,
        )
        existing_volumes = [
            volume
            for volume in (f"{self.project}_openobserve-data", f"{self.project}_sandbox-executor-data")
            if self.command(["docker", "--context", self.context, "volume", "inspect", volume], check=False).returncode == 0
        ]
        existing_product_image = self.command(
            ["docker", "--context", self.context, "image", "inspect", self.product_image],
            check=False,
        )
        if existing_containers or existing_network.returncode == 0 or existing_volumes or existing_product_image.returncode == 0:
            raise AcceptanceError("run-specific Compose resource names already exist; refusing to reuse or remove them")

        preexisting: list[str] = []
        for image in HOST_IMAGES:
            result = self.command(
                ["docker", "--context", self.context, "image", "inspect", "--format", "{{.Id}}", image],
                check=False,
            )
            image_id = result.stdout.strip() if result.returncode == 0 else None
            self.image_inventory[image] = image_id
            preexisting.append(f"image={image} preexisting={'yes' if image_id else 'no'} id={image_id or 'absent'}")
        self.image_inventory[self.product_image] = None
        preexisting.append(f"image={self.product_image} preexisting=no id=absent (run-unique tag)")
        self.record("image-inventory-before.txt", "\n".join(preexisting) + "\n")

    def write_override(self) -> None:
        self.override_file.write_text(
            """services:
  zubrium-obs:
    image: ${ZUBRIUM_QA_IMAGE:?set unique product image}
    environment:
      ZUBRIUM_BUILD_IDENTITY: ${WEBSITE_QA_BUILD_IDENTITY:?set run-scoped build identity}
    volumes:
      - ${RUNNER_TEMP_ROOT:?set run root}/qa-github-app.pem:/run/secrets/qa-github-app.pem:ro
    depends_on:
      sandbox-executor:
        condition: service_healthy
    labels:
      com.website-engine.qa.run: ${WEBSITE_QA_RUN_ID:?set run id}
  openobserve:
    image: openobserve/openobserve:v1.1.2@sha256:4a154849432f75c4fb024de32fe34163c02406c905dab22bf8d213d2e3386392
  sandbox-executor:
    profiles: [observability]
    image: ${SANDBOX_EXECUTOR_IMAGE:?set immutable executor image}
    privileged: true
    restart: "no"
    environment:
      DOCKER_TLS_CERTDIR: /certs
      DOCKER_TLS_SAN: DNS:sandbox-executor
    volumes:
      - /var/lib/zubrium:/var/lib/zubrium
      - ${GITHUB_WORKSPACE_HOST_DIRECTORY:?set checkout path}:/workspace:ro
      - ${RUNNER_TEMP_ROOT:?set run root}/executor-certs:/certs
      - sandbox-executor-data:/var/lib/docker
    healthcheck:
      test:
        - CMD-SHELL
        - >-
          test -s /certs/client/ca.pem &&
          test -s /certs/client/cert.pem &&
          test -s /certs/client/key.pem &&
          docker --host=tcp://127.0.0.1:2376 --tlsverify
          --tlscacert=/certs/client/ca.pem --tlscert=/certs/client/cert.pem
          --tlskey=/certs/client/key.pem version >/dev/null 2>&1
      interval: 2s
      timeout: 5s
      retries: 90
      start_period: 5s
  prerender-qa-runner:
    profiles: [observability]
    image: golang:1.26-alpine
    restart: "no"
    working_dir: /workspace
    volumes:
      - ${GITHUB_WORKSPACE_HOST_DIRECTORY:?set checkout path}:/workspace:ro
      - ${ZUBRIUM_SANDBOX_STAGING_HOST_DIRECTORY:?set a dedicated executor-visible staging directory}:/var/lib/zubrium
      - ${ZUBRIUM_SANDBOX_TLS_HOST_DIRECTORY:?set the mTLS client material directory}:/run/secrets/zubrium-sandbox:ro
    environment:
      HOME: /tmp
      GOCACHE: /tmp/go-build-cache
      GOMODCACHE: /tmp/go-module-cache
      TMPDIR: /var/lib/zubrium/prerender
      WEBSITE_QA_PRERENDER_IMAGE: ${WEBSITE_QA_PRERENDER_IMAGE:?set the immutable Prerender image ID}
      WEBSITE_TEST_SANDBOX_DOCKER_BINARY: /usr/bin/docker
      WEBSITE_TEST_SANDBOX_DOCKER_HOST: tcp://sandbox-executor:2376
      WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE: /run/secrets/zubrium-sandbox/ca.pem
      WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE: /run/secrets/zubrium-sandbox/client.pem
      WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE: /run/secrets/zubrium-sandbox/client-key.pem
    command:
      - /bin/sh
      - -c
      - apk add --no-cache docker-cli python3 && exec python3 /workspace/tests/qa/run-prerender-docker-acceptance.py
    cpus: 2.0
    mem_limit: 2g
    pids_limit: 256
volumes:
  sandbox-executor-data:
""",
            encoding="utf-8",
        )
        if self.shard_count:
            text = self.override_file.read_text(encoding="utf-8")
            marker = "    environment:\n      ZUBRIUM_BUILD_IDENTITY:"
            if text.count(marker) != 1:
                raise AcceptanceError("cannot set QA shard environment")
            text = text.replace(marker, "    environment:\n" + shard_layout.override_environment(self.run_id, self.shard_count) + "      ZUBRIUM_BUILD_IDENTITY:", 1)
            self.override_file.write_text(text, encoding="utf-8")
        self.override_file.chmod(0o600)

    def write_config(self, image_id: str) -> None:
        source = (self.workspace / "main/config.observability.yaml.example").read_text(encoding="utf-8")
        replacements = (
            (r'(?m)^(\s*docker_host:\s*).+$', '"tcp://sandbox-executor:2376"', "sandbox executor endpoint"),
            (r'(?m)^(\s*sandbox_image:\s*).+$', json.dumps(image_id), "immutable Prerender image ID"),
            (r'(?m)^(\s*sandbox_platform:\s*).+$', json.dumps(SANDBOX_PLATFORM), "sandbox platform"),
            (r'(?m)^(\s*staging_directory:\s*).+$', json.dumps(str(STAGING_CHILD)), "staging directory"),
            (r'(?m)^(\s*cpus:\s*).+$', json.dumps(SANDBOX_CPUS), "sandbox CPU limit"),
            (r'(?m)^(\s*memory_limit_bytes:\s*).+$', str(SANDBOX_MEMORY_LIMIT_BYTES), "sandbox memory limit"),
            (r'(?m)^(\s*pids_limit:\s*).+$', str(SANDBOX_PIDS_LIMIT), "sandbox process limit"),
        )
        text = source
        for pattern, replacement, label in replacements:
            text, count = re.subn(pattern, lambda match: match.group(1) + replacement, text, count=1)
            if count != 1:
                raise AcceptanceError(f"cannot set {label} in observability config example")
        if self.full_browser:
            for key, value in {
                # Capacity prepares independent sessions before the measured interval.
                "visitor_session_ttl": "30m" if self.env.get("WEBSITE_QA_CAPACITY_RPS") else "1m",
                "visitor_session_cleanup_interval": "2s",
                "export_max_concurrent": "1",
                "export_max_rows": "30",
                "export_max_bytes": "16384",
            }.items():
                text, count = re.subn(rf"(?m)^(\s*{key}:\s*).+$", lambda match: match.group(1) + value, text)
                if count != 1:
                    raise AcceptanceError(f"cannot set browser acceptance limit {key}")
            if "\nmedia:\n" in text or "\nhttp:\n" not in text:
                raise AcceptanceError("cannot insert explicit browser media configuration")
            media = (
                "media:\n"
                "  service_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL\n"
                f"  sandbox_image: {json.dumps(MEDIA_IMAGE)}\n"
                f"  staging_directory: {json.dumps(str(MEDIA_STAGING))}\n"
                "  processor_version: ffmpeg-7.1-web019\n"
                '  cpus: "1"\n'
                "  memory_limit_bytes: 536870912\n"
                "  pids_limit: 128\n"
                "  max_input_bytes: 4194304\n"
                "  max_output_bytes: 8388608\n"
                "  max_pixels: 16777216\n"
                "  max_streams: 4\n"
                "  max_frames: 216000\n"
                "  max_concurrency: 2\n"
                "  timeout: 90s\n"
            )
            text = text.replace("\nhttp:\n", "\n" + media + "\nhttp:\n", 1)
        if "- http://127.0.0.1:8081" not in text:
            raise AcceptanceError("Router form Origin does not match the Compose loopback listener")
        if "public_listen_address: 0.0.0.0:8081" not in text:
            raise AcceptanceError("Router config does not select the single Compose public listener")

        if re.search(r"(?m)^(?:shop|feature_import):", text):
            raise AcceptanceError("base config already contains Shop or feature import")
        shop = (
            "shop:\n"
            "  app_id: 1\n"
            "  private_key_file: /run/secrets/qa-github-app.pem\n"
            "  service_credential_env: ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL\n"
            "  output_groups: [features]\n"
            "  timeout: 30s\n"
            "  poll_tick: 30s\n"
            "  max_preview_pages: 1000\n"
            "  max_import_polls: 120\n"
            "  max_json_bytes: 1048576\n"
            "  max_manifest_bytes: 1048576\n"
            "  max_archive_bytes: 67108864\n"
            "  max_release_pages: 10\n"
            "  max_asset_pages: 10\n"
            "  max_redirects: 3\n\n"
        )
        if text.count("\nhttp:\n") != 1:
            raise AcceptanceError("cannot insert Shop configuration")
        text = text.replace("\nhttp:\n", "\n" + shop + "http:\n", 1)
        if self.shard_count:
            text = shard_layout.inject(text, self.shard_count)
        self.base_config_text = text
        # The bootstrap FileSet is never used for imports. Replace it with the
        # run-created FileSet before starting any import workflow.
        bootstrap_text = inject_provider_config(text, str(uuid.uuid4()), str(PROVIDER_FIXTURE_STAGING))
        temporary = self.run_root / "config.yaml.tmp"
        temporary.write_text(bootstrap_text, encoding="utf-8")
        temporary.chmod(0o400)
        self.command(["sudo", "chown", "1000:1000", str(temporary)])
        os.replace(temporary, self.config_file)
        self.command(["sudo", "chown", "1000:1000", str(self.config_file)])
        self.record("config-used.yaml", bootstrap_text)

    def install_provider_config(self, file_set_id: str, bindings: list[dict[str, str]] | None = None) -> None:
        if not self.base_config_text:
            raise AcceptanceError("the validated base configuration is unavailable for provider QA")
        text = inject_provider_config(
            self.base_config_text,
            file_set_id,
            str(PROVIDER_FIXTURE_STAGING),
            bindings,
        )
        temporary = self.run_root / "config.provider.yaml.tmp"
        if temporary.exists() or temporary.is_symlink():
            raise AcceptanceError("provider configuration temporary path unexpectedly exists")
        temporary.write_text(text, encoding="utf-8")
        temporary.chmod(0o400)
        self.command(["sudo", "chown", "1000:1000", str(temporary)])
        os.replace(temporary, self.config_file)
        self.command(["sudo", "chown", "1000:1000", str(self.config_file)])
        evidence_name = "config-provider-publication.yaml" if bindings is not None else "config-provider-import.yaml"
        self.record(evidence_name, text)
        self.compose("config", "--quiet", timeout=60, evidence_name=f"{evidence_name.removesuffix('.yaml')}-validation.txt")

    def install_browser_config(self, state: dict[str, Any]) -> None:
        text = inject_browser_config(self.base_config_text, state)
        temporary = self.run_root / "config.browser.yaml.tmp"
        with temporary.open("x", encoding="utf-8") as output:
            output.write(text)
        temporary.chmod(0o400)
        self.command(["sudo", "chown", "1000:1000", str(temporary)])
        os.replace(temporary, self.config_file)
        self.record("config-browser-publication.yaml", text)
        self.compose("config", "--quiet", timeout=60, evidence_name="config-browser-validation.txt")

    def coordinator_transition_count(self, active_instances: bool = False) -> int:
        # Only the run-scoped Compose PostgreSQL service is queried. No rows
        # are modified and no workflow payloads or credentials are recorded.
        query = ("SELECT count(*) FROM coordination.instances WHERE lease_until > clock_timestamp()"
                 if active_instances else
                 "SELECT count(*) FROM coordination.workflows WHERE state IN ('queued','running')")
        result = self.compose("exec", "-T", "obs-postgres", "psql", "-X", "-qAt",
                              "-v", "ON_ERROR_STOP=1", "-U", "obs_admin", "-d", "zubrium_obs",
                              "-c", query, timeout=30)
        value = result.stdout.strip()
        if not value.isdecimal():
            raise AcceptanceError("invalid disposable Coordinator count")
        return int(value)

    def record_coordinator_diagnostics(self) -> None:
        if not self.compose_resources_started or not self.context_created:
            return
        lines = [f"phase={self.phase}"]
        for active, label in ((False, "pending_workflows"), (True, "active_instance_leases")):
            try:
                lines.append(f"{label}={self.coordinator_transition_count(active)}")
            except Exception:
                lines.append(f"{label}=unavailable")
        self.record("coordinator-transition-diagnostics.txt", "\n".join(lines) + "\n")

    def wait_coordinator_transition(self, active_instances: bool, seconds: int) -> None:
        deadline = time.monotonic() + seconds
        while self.coordinator_transition_count(active_instances):
            if time.monotonic() >= deadline:
                kind = "active instance leases" if active_instances else "pending workflows"
                raise AcceptanceError(f"Coordinator transition timed out waiting for {kind}")
            time.sleep(1)

    def restart_product_with_config(self, phase: str, evidence_name: str) -> None:
        self.phase = phase
        self.wait_coordinator_transition(False, 120)
        self.compose("stop", "--timeout", "45", "zubrium-obs", timeout=60,
                     evidence_name=f"{phase}-stop.txt")
        self.wait_coordinator_transition(True, 45)
        if self.coordinator_transition_count(False):
            raise AcceptanceError("Coordinator acquired pending work during shutdown")
        self.compose(
            "up", "-d", "--force-recreate", "zubrium-obs", timeout=300,
            evidence_name=f"{phase}-restart.txt",
        )
        self.wait_service("zubrium-obs", "running", timeout=60)
        health_status, identity = self.wait_http("/healthz")
        ready_status, _ = self.wait_http("/readyz")
        validate_health_readiness(
            health_status,
            identity,
            ready_status,
            self.values["WEBSITE_QA_BUILD_IDENTITY"],
            phase,
        )
        self.append(
            evidence_name,
            f"phase={phase}\nGET /healthz status={health_status} build_identity={identity}\n"
            f"GET /readyz status={ready_status}\nconfig_restart=PASS\n",
        )

    def prepare_staging(self) -> None:
        create = (
            "import os,pathlib,sys; "
            "root=pathlib.Path(sys.argv[1]); child=pathlib.Path(sys.argv[2]); feature=pathlib.Path(sys.argv[3]); "
            "assert not root.exists() and not root.is_symlink(), 'staging root appeared after preflight'; "
            "root.mkdir(mode=0o700); os.chown(root,1000,1000); "
            "child.mkdir(mode=0o700); os.chown(child,1000,1000); "
            "feature.mkdir(mode=0o700); os.chown(feature,1000,1000); "
            "marker=root/'.website-engine-qa-run'; marker.write_text(sys.argv[4]+'\\n'); "
            "os.chown(marker,1000,1000); marker.chmod(0o600)"
        )
        self.command(
            ["sudo", "python3", "-c", create, str(STAGING_ROOT), str(STAGING_CHILD), str(PROVIDER_FIXTURE_STAGING), self.run_id],
            evidence_name="staging-permissions.txt",
        )
        self.staging_created = True
        if self.full_browser:
            self.command(["sudo", "install", "-d", "-o", "1000", "-g", "1000", "-m", "0700",
                          str(MEDIA_STAGING)], evidence_name="media-staging-permissions.txt")

    def compose_config_summary(self) -> dict[str, Any]:
        raw = self.compose("config", "--format", "json", timeout=60).stdout
        config = json.loads(raw)
        services = config.get("services", {})
        if "sandbox-executor" not in services or "zubrium-obs" not in services or "prerender-qa-runner" not in services:
            raise AcceptanceError("resolved Compose config omitted the product, sandbox executor or Prerender QA runner")
        build_identity = services["zubrium-obs"].get("environment", {}).get("ZUBRIUM_BUILD_IDENTITY")
        if build_identity != self.values["WEBSITE_QA_BUILD_IDENTITY"]:
            raise AcceptanceError("resolved product Compose config omitted the run-scoped build identity")
        for service_name, target in (("zubrium-obs", "/var/lib/zubrium"), ("sandbox-executor", "/var/lib/zubrium")):
            mounts = services[service_name].get("volumes", [])
            matching = [mount for mount in mounts if mount.get("target") == target and mount.get("type") == "bind"]
            if len(matching) != 1 or matching[0].get("source") != str(STAGING_ROOT):
                raise AcceptanceError(f"{service_name} does not mount host /var/lib/zubrium at the identical container path")
        runner = services["prerender-qa-runner"]
        runner_mounts = runner.get("volumes", [])
        for target, source in (
            ("/workspace", str(self.workspace)),
            ("/var/lib/zubrium", str(STAGING_ROOT)),
            ("/run/secrets/zubrium-sandbox", str(self.client_tls)),
        ):
            matching = [mount for mount in runner_mounts if mount.get("target") == target and mount.get("type") == "bind"]
            if len(matching) != 1 or matching[0].get("source") != source:
                raise AcceptanceError(f"Prerender QA runner has an unexpected {target} mount")
        if runner.get("ports") or runner.get("image") != "golang:1.26-alpine":
            raise AcceptanceError("Prerender QA runner must use the recorded helper image without host ports")
        runner_environment = runner.get("environment", {})
        if runner_environment.get("WEBSITE_QA_PRERENDER_IMAGE") != self.env.get("WEBSITE_QA_PRERENDER_IMAGE"):
            raise AcceptanceError("Prerender QA runner does not use the exact immutable sandbox image ID")

        all_ports: list[tuple[str, int, int, str]] = []
        for service_name, service in services.items():
            for port in service.get("ports", []) or []:
                all_ports.append((service_name, int(port["target"]), int(port["published"]), str(port.get("host_ip", ""))))
        public = [entry for entry in all_ports if entry[1] == 8081]
        if public != [("zubrium-obs", 8081, 18081, "127.0.0.1")]:
            raise AcceptanceError(f"Compose must publish exactly one loopback public Router listener, got {public}")
        if services["sandbox-executor"].get("ports"):
            raise AcceptanceError("mTLS sandbox executor must not publish a host port")
        expected = {
            ("obs-postgres", 5432, 15432, "127.0.0.1"),
            ("obs-minio", 5000, 15900, "127.0.0.1"),
            ("openobserve", 5080, 15080, "127.0.0.1"),
            ("otel-collector", 4318, 14318, "127.0.0.1"),
            ("otel-collector", 4317, 14317, "127.0.0.1"),
            ("zubrium-obs", 8080, 18080, "127.0.0.1"),
            ("zubrium-obs", 8081, 18081, "127.0.0.1"),
        }
        if set(all_ports) != expected:
            raise AcceptanceError(f"resolved Compose host ports differ from preflight manifest: {sorted(all_ports)}")
        self.compose_definition_ready = True
        return {
            "services": sorted(services),
            "ports": [
                {"service": service, "container_port": target, "host_port": published, "host_ip": host_ip}
                for service, target, published, host_ip in all_ports
            ],
            "staging_mounts": {
                service: [mount for mount in services[service].get("volumes", []) if mount.get("target") == "/var/lib/zubrium"]
                for service in ("zubrium-obs", "sandbox-executor")
            },
            "executor_host_ports": services["sandbox-executor"].get("ports", []),
            "prerender_qa_runner": {
                "image": runner.get("image"),
                "ports": runner.get("ports", []),
                "mounts": [mount for mount in runner_mounts if mount.get("target") in ("/workspace", "/var/lib/zubrium", "/run/secrets/zubrium-sandbox")],
                "sandbox_image": runner_environment.get("WEBSITE_QA_PRERENDER_IMAGE"),
                "resource_limits": {key: runner.get(key) for key in ("cpus", "mem_limit", "pids_limit")},
            },
            "named_volumes": sorted(config.get("volumes", {})),
            "project_networks": sorted(config.get("networks", {})),
        }

    def wait_service(self, service: str, desired: str, timeout: int = 180) -> str:
        deadline = time.monotonic() + timeout
        last = "container not created"
        while time.monotonic() < deadline:
            result = self.compose("ps", "--all", "--quiet", service, check=False)
            container_id = result.stdout.strip().splitlines()[0] if result.returncode == 0 and result.stdout.strip() else ""
            if container_id:
                state = self.command(
                    ["docker", "--context", self.context, "inspect", "--format", "{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}|{{.State.ExitCode}}", container_id],
                    check=False,
                )
                last = state.stdout.strip()
                parts = last.split("|")
                status = parts[0] if parts else ""
                health = parts[1] if len(parts) > 1 else ""
                exit_code = parts[2] if len(parts) > 2 else ""
                if desired == "healthy" and health == "healthy":
                    return container_id
                if desired == "running" and status == "running":
                    return container_id
                if desired == "exited-0" and status == "exited" and exit_code == "0":
                    return container_id
                if status == "exited" and desired != "exited-0":
                    break
            time.sleep(2)
        raise AcceptanceError(f"service {service} did not reach {desired}; last state: {last}")

    def prepare_browser(self) -> None:
        source = self.workspace / "tests" / "e2e"
        shutil.copytree(source, self.e2e_dir, ignore=shutil.ignore_patterns("node_modules", "test-results", "playwright-report"))
        npm_cache = self.run_root / "npm-cache"
        browser_path = self.run_root / "playwright-browsers"
        npm_cache.mkdir(mode=0o700)
        browser_path.mkdir(mode=0o700)
        browser_env = self.env.copy()
        browser_env["npm_config_cache"] = str(npm_cache)
        browser_env["PLAYWRIGHT_BROWSERS_PATH"] = str(browser_path)
        self.command(["npm", "ci", "--no-audit", "--no-fund"], env=browser_env, cwd=self.e2e_dir, timeout=600, evidence_name="playwright-install.txt")
        self.env["PLAYWRIGHT_BROWSERS_PATH"] = str(browser_path)
        self.env["PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH"] = self.browser_executable or ""
        self.assert_disk(DISK_START_BYTES, "before creating Compose resources after Playwright dependencies")

    def start_dependencies(self) -> str:
        # Retry explicit registry rate limits before creating containers.
        # QA uses the upstream Docker Hub image because public ECR throttled shared runners.
        image = "openobserve/openobserve:v1.1.2@sha256:4a154849432f75c4fb024de32fe34163c02406c905dab22bf8d213d2e3386392"
        for attempt, delay in enumerate((0, 15, 30, 60, 120)):
            if delay:
                time.sleep(delay)
            pull = self.command(["docker", "--context", self.context, "pull", image],
                                timeout=180, check=False, evidence_name="openobserve-pull.txt")
            if pull.returncode == 0:
                break
            if not any(marker in pull.stdout.lower() for marker in ("toomanyrequests", "data limit exceeded", "429 too many")):
                raise AcceptanceError("OpenObserve image pull failed: " + self.redact(pull.stdout)[-2000:])
        else:
            raise AcceptanceError("OpenObserve registry rate limit persisted after five attempts")
        self.compose_resources_started = True
        self.compose(
            "up",
            "-d",
            "sandbox-executor",
            "obs-postgres",
            "obs-minio",
            "openobserve",
            "otel-collector",
            timeout=240,
            evidence_name="compose-dependencies-start.txt",
        )
        executor_id = self.wait_service("sandbox-executor", "healthy", timeout=180)
        self.wait_service("obs-postgres", "healthy", timeout=180)
        self.wait_service("obs-minio", "healthy", timeout=180)
        self.append("compose-dependencies-start.txt", "PostgreSQL, Moto S3, OpenObserve, Collector and TLS executor became healthy/started.\n")
        if self.full_browser:
            self.command(["docker", "--context", self.context, "exec", executor_id,
                          "docker", "pull", "--platform", SANDBOX_PLATFORM, MEDIA_IMAGE],
                         timeout=600, evidence_name="media-executor-image.txt")

        self.compose("up", "-d", "obs-minio-init", timeout=120, evidence_name="moto-bucket-init.txt")
        self.wait_service("obs-minio-init", "exited-0", timeout=120)
        self.append("moto-bucket-init.txt", "bucket=zubrium-private public-access-block=enabled exit=0\n")

        self.command(["sudo", "install", "-d", "-o", "1000", "-g", "1000", "-m", "0700", str(self.client_tls)], evidence_name="mtls-material.txt")
        self.command(["sudo", "install", "-o", "1000", "-g", "1000", "-m", "0644", str(self.executor_certs / "client/ca.pem"), str(self.client_tls / "ca.pem")], evidence_name="mtls-material.txt")
        self.command(["sudo", "install", "-o", "1000", "-g", "1000", "-m", "0644", str(self.executor_certs / "client/cert.pem"), str(self.client_tls / "client.pem")], evidence_name="mtls-material.txt")
        self.command(["sudo", "install", "-o", "1000", "-g", "1000", "-m", "0600", str(self.executor_certs / "client/key.pem"), str(self.client_tls / "client-key.pem")], evidence_name="mtls-material.txt")
        self.command(["sudo", "chmod", "0700", str(self.client_tls)])
        self.command(["sudo", "openssl", "x509", "-in", str(self.executor_certs / "server/cert.pem"), "-noout", "-subject", "-issuer", "-ext", "subjectAltName"], evidence_name="mtls-material.txt")

        self.command(
            [
                "docker",
                "--context",
                self.context,
                "exec",
                executor_id,
                "docker",
                "image",
                "build",
                "--pull",
                "--platform",
                "linux/amd64",
                "--tag",
                f"website-engine-prerender:{self.run_id}",
                "--file",
                "/workspace/workers/prerender/image/Dockerfile",
                "/workspace/workers/prerender/image",
            ],
            timeout=1200,
            evidence_name="prerender-image-build.txt",
        )
        image_result = self.command(
            ["docker", "--context", self.context, "exec", executor_id, "docker", "image", "inspect", "--format", "{{.Id}}", f"website-engine-prerender:{self.run_id}"],
            evidence_name="prerender-image-id.txt",
        )
        self.image_id = image_result.stdout.strip()
        if not re.fullmatch(r"sha256:[a-f0-9]{64}", self.image_id):
            raise AcceptanceError("Prerender executor image did not resolve to an immutable Docker image ID")
        self.env["WEBSITE_QA_PRERENDER_IMAGE"] = self.image_id
        self.append("prerender-image-id.txt", f"immutable_image_id={self.image_id}\nplatform=linux/amd64\n")
        self.write_config(self.image_id)
        self.assert_disk(DISK_FLOOR_BYTES, "after sandbox image build")
        return executor_id

    def provision_shard_databases(self) -> None:
        if not self.shard_count:
            return
        names = shard_layout.database_names(self.run_id, self.shard_count)
        for name in names:
            if not re.fullmatch(r"[a-z0-9_]{1,63}", name):
                raise AcceptanceError("invalid disposable database name")
            exists = self.compose("exec", "-T", "obs-postgres", "psql", "-U", "obs_admin", "-d", "postgres", "-At", "-v", "ON_ERROR_STOP=1", "-c", f"SELECT count(*) FROM pg_database WHERE datname = '{name}'", timeout=60)
            if exists.stdout.strip() != "0":
                raise AcceptanceError("disposable shard database already exists")
            self.compose("exec", "-T", "obs-postgres", "psql", "-U", "obs_admin", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-c", f'CREATE DATABASE "{name}" OWNER obs_migrator', timeout=60, evidence_name="shard-database-provision.txt")
        self.append("shard-database-provision.txt", "cleanup=run-owned PostgreSQL container with tmpfs; no persistent database volume\n")

    def build_and_check_product(self) -> None:
        self.compose("config", "--quiet", timeout=60, evidence_name="compose-config-check.txt")
        self.compose("build", "--pull", "--progress", "plain", "zubrium-obs", timeout=1800, evidence_name="product-image-build.txt")
        self.assert_disk(DISK_FLOOR_BYTES, "after full-profile product image build")
        result = self.command(["docker", "--context", self.context, "image", "inspect", "--format", "{{.Id}}", self.product_image])
        self.product_image_id = result.stdout.strip()
        if not re.fullmatch(r"sha256:[a-f0-9]{64}", self.product_image_id):
            raise AcceptanceError("product image is not available under its run-unique image tag")
        self.record(
            "product-image-id.txt",
            f"product_image={self.product_image}\nimmutable_image_id={self.product_image_id}\nbuild_tags=full\ncheckout_sha={self.checkout_sha}\n",
        )

        self.compose(
            "run",
            "--rm",
            "--no-deps",
            "--name",
            f"{self.project}-config-check",
            "zubrium-obs",
            "--check-config",
            "/etc/zubrium/config.yaml",
            timeout=120,
            evidence_name="application-config-check.txt",
        )

    def run_sandbox_probe(self, executor_id: str) -> None:
        mount_probe_container = f"zubrium-prerender-qa-mount-probe-{os.environ['GITHUB_RUN_ID']}-{os.environ['GITHUB_RUN_ATTEMPT']}"
        probe_container = f"zubrium-prerender-qa-probe-{os.environ['GITHUB_RUN_ID']}-{os.environ['GITHUB_RUN_ATTEMPT']}"
        probe_dir = SANDBOX_PROBE_DIRECTORY
        self.command(
            ["sudo", "install", "-d", "-o", "1000", "-g", "1000", "-m", SANDBOX_PROBE_DIRECTORY_MODE, str(probe_dir)],
            evidence_name="sandbox-probe-setup.txt",
        )
        for source, target, mode in (
            (self.workspace / "workers/prerender/runner.mjs", probe_dir / "runner.mjs", "0644"),
            (self.workspace / "workers/prerender/image/seccomp.json", probe_dir / "seccomp.json", "0644"),
        ):
            self.command(
                ["sudo", "install", "-o", "1000", "-g", "1000", "-m", mode, str(source), str(target)],
                evidence_name="sandbox-probe-setup.txt",
            )
        self.append(
            "sandbox-probe-setup.txt",
            f"probe_directory={probe_dir}\nprobe_files=runner.mjs,seccomp.json from checkout {self.checkout_sha}\n"
            "input=probe mode only; no feature, user or database content is mounted\n",
        )
        probe_paths = [str(probe_dir), str(probe_dir / "runner.mjs"), str(probe_dir / "seccomp.json")]
        self.command(
            ["sudo", "stat", "-c", "%u:%g %a %n", *probe_paths],
            evidence_name="sandbox-probe-path-verification.txt",
        )
        self.command(
            [
                "docker",
                "--context",
                self.context,
                "exec",
                executor_id,
                "stat",
                "-c",
                "%u:%g %a %n",
                *probe_paths,
            ],
            evidence_name="sandbox-probe-path-verification.txt",
        )

        mount_args = sandbox_mount_probe_args(self.image_id, mount_probe_container)
        args = sandbox_probe_args(self.image_id, probe_container)
        mount_cleanup_args = mount_args[:6] + ["rm", "--force", mount_probe_container]
        cleanup_args = args[:6] + ["rm", "--force", probe_container]
        cleanup_trap = (
            shlex.join(mount_cleanup_args) + " >/dev/null 2>&1 || true; "
            + shlex.join(cleanup_args) + " >/dev/null 2>&1 || true"
        )
        trap = "trap " + shlex.quote(cleanup_trap) + " EXIT HUP INT TERM"
        helper_stat = shlex.join(["stat", "-c", "%u:%g %a %n", *probe_paths])
        script = trap + "\nset -eu\n" + helper_stat + "\n" + shlex.join(mount_args) + "\n" + shlex.join(args)
        helper_name = f"{self.project}-sandbox-probe"
        result = self.compose(
            "run",
            "--rm",
            "--no-deps",
            "--name",
            helper_name,
            "--user",
            "1000:1000",
            "--entrypoint",
            "/bin/sh",
            "zubrium-obs",
            "-c",
            script,
            timeout=180,
            check=False,
            evidence_name="sandbox-docker-probe.txt",
        )
        cleanup_script = sandbox_probe_cleanup_script((mount_probe_container, probe_container))
        cleanup = self.compose(
            "run",
            "--rm",
            "--no-deps",
            "--name",
            f"{self.project}-sandbox-probe-cleanup",
            "--user",
            "1000:1000",
            "--entrypoint",
            "/bin/sh",
            "zubrium-obs",
            "-c",
            cleanup_script,
            timeout=60,
            check=False,
            evidence_name="sandbox-probe-cleanup.txt",
        )
        if cleanup.returncode != 0:
            raise AcceptanceError(f"run-scoped sandbox diagnostic container cleanup failed (exit {cleanup.returncode})")
        if result.returncode != 0:
            raise AcceptanceError(
                f"isolated production-equivalent Chromium probe failed (exit {result.returncode}); "
                "see sandbox-docker-probe.txt for the raw probe-only Docker diagnostic"
            )
        self.append(
            "sandbox-docker-probe.txt",
            f"result=PASS\nimage_id={self.image_id}\ncontainer={probe_container}\n"
            f"mount_probe_container={mount_probe_container}\n"
            "security_limits=production config values; mTLS executor; no network; seccomp; no-new-privileges; "
            "read-only root; 64MiB tmpfs; CPU/memory/PID caps; pwuser; probe mode only\n",
        )

    def wait_http(self, path: str, timeout: int = 240) -> tuple[int, str]:
        deadline = time.monotonic() + timeout
        last_error = "not attempted"
        next_container_check = time.monotonic() + 10
        while time.monotonic() < deadline:
            connection = None
            try:
                connection = HTTPConnection("127.0.0.1", 18080, timeout=4)
                connection.request("GET", path, headers={"Cache-Control": "no-store"})
                response = connection.getresponse()
                response.read()
                identity = response.getheader("X-Zubrium-Build-Identity", "")
                if response.status == 204:
                    return response.status, identity
                last_error = f"HTTP {response.status} for {path}"
            except OSError as error:
                last_error = str(error)
            finally:
                if connection is not None:
                    connection.close()
            if time.monotonic() >= next_container_check:
                container = self.compose("ps", "--all", "--quiet", "zubrium-obs", check=False).stdout.strip()
                if container:
                    state = self.command(["docker", "inspect", "--format", "{{.State.Status}} {{.State.ExitCode}}", container],
                                         check=False).stdout.strip()
                    if state.startswith(("exited ", "dead ")):
                        logs = self.compose("logs", "--no-color", "--tail", "80", "zubrium-obs", check=False).stdout
                        raise AcceptanceError(f"product container {state}; startup logs:\n{self.redact(logs)[-5000:]}")
                next_container_check = time.monotonic() + 10
            time.sleep(2)
        raise AcceptanceError(f"{path} did not return 204 within {timeout}s: {last_error}")

    def provision_service_credentials(self) -> None:
        state_file = self.run_root / "service-identities.json"
        if state_file.exists() or state_file.is_symlink():
            raise AcceptanceError("run-scoped Core service-identity state path already exists")
        env = self.env.copy()
        env.update(
            {
                "E2E_ADMIN_URL": "http://127.0.0.1:18080",
                "E2E_PUBLIC_URL": "http://127.0.0.1:18081",
                "E2E_BOOTSTRAP_CREDENTIAL": self.values["OBS_BOOTSTRAP_SECRET"],
                "E2E_RUN_ID": self.run_id,
                "E2E_STATE_FILE": str(state_file),
            }
        )
        self.command(
            ["node", str(self.e2e_dir / "setup.mjs"), "provision-services"],
            env=env,
            cwd=self.e2e_dir,
            timeout=180,
            evidence_name="service-identity-provisioning.txt",
        )
        if not state_file.is_file() or state_file.is_symlink():
            raise AcceptanceError("Core service-identity provisioning did not create its private result")
        state_file.chmod(0o600)
        state = json.loads(state_file.read_text(encoding="utf-8"))
        if state.get("runId") != self.run_id:
            raise AcceptanceError("Core service-identity result belongs to a different QA run")
        self.values = with_provisioned_service_credentials(self.values, state.get("serviceCredentials", {}))
        self.secrets = [self.values[key] for key in SECRET_KEYS]
        temporary = self.run_root / "compose.env.provisioned"
        temporary.write_text("".join(f"{key}={value}\n" for key, value in self.values.items()), encoding="utf-8")
        temporary.chmod(0o600)
        os.replace(temporary, self.env_file)
        if self.env_file.stat().st_mode & 0o777 != 0o600:
            raise AcceptanceError("provisioned Compose credentials file is not mode 0600")
        self.append(
            "service-identity-provisioning.txt",
            "input=full profile ready on an empty disposable Core database; service env initially references only the one-time bootstrap credential\n"
            "action=POST /api/admin/principals for Router, Forms, Content and Website; authenticate each issued credential through /api/admin/session; atomically replace Compose env credentials\n"
            "expected=four active principals with module/file group grants; unique credentials differ from bootstrap and each other; no secret is persisted in evidence\n"
            + "\n".join(
                f"{name}_principal_id={state['serviceCredentials'][name]['id']}"
                for name in SERVICE_NAMES
            )
            + "\ncredential_values=redacted\nresult=PASS\ndenominator=1/1 Compose service-identity bootstrap scenario\n",
        )

    def run_smoke(self, executor_id: str) -> None:
        self.phase = "bootstrap"
        self.compose("up", "-d", "zubrium-obs", timeout=300, evidence_name="compose-bootstrap-start.txt")
        self.wait_service("zubrium-obs", "running", timeout=60)
        bootstrap_health, bootstrap_identity = self.wait_http("/healthz")
        bootstrap_ready, _ = self.wait_http("/readyz")
        validate_health_readiness(
            bootstrap_health,
            bootstrap_identity,
            bootstrap_ready,
            self.values["WEBSITE_QA_BUILD_IDENTITY"],
            "bootstrap",
        )
        self.record(
            "compose-bootstrap-readiness.txt",
            f"bootstrap phase GET /healthz status={bootstrap_health} build_identity={bootstrap_identity}\n"
            f"bootstrap phase GET /readyz status={bootstrap_ready} build_identity_header=not-emitted-by-transport-contract\n",
        )
        self.provision_service_credentials()
        self.compose(
            "up", "-d", "--force-recreate", "zubrium-obs", timeout=300,
            evidence_name="compose-product-start.txt",
        )
        self.wait_service("zubrium-obs", "running", timeout=60)
        health_status, identity = self.wait_http("/healthz")
        ready_status, _ = self.wait_http("/readyz")
        validate_health_readiness(
            health_status,
            identity,
            ready_status,
            self.values["WEBSITE_QA_BUILD_IDENTITY"],
            "final dedicated-credential",
        )
        self.record(
            "health-readiness.txt",
            f"final dedicated-credential phase GET http://127.0.0.1:18080/healthz status={health_status} build_identity={identity}\n"
            f"GET http://127.0.0.1:18080/readyz status={ready_status} build_identity_header=not-emitted-by-transport-contract\n",
        )
        if identity != bootstrap_identity:
            raise AcceptanceError("build identity changed between bootstrap and production credential phases")

        mapping = self.compose("port", "zubrium-obs", "8081", evidence_name="router-listener.txt").stdout.strip()
        if mapping != "127.0.0.1:18081":
            raise AcceptanceError(f"the single public Router listener maps unexpectedly: {mapping}")
        self.append("router-listener.txt", "public_listener_count=1\npath_match=path-only (Host and forwarded host are not part of route identity)\n")

        app_id = self.wait_service("zubrium-obs", "running", timeout=10)
        mtls = self.command(
            [
                "docker",
                "--context",
                self.context,
                "exec",
                "--user",
                "1000:1000",
                app_id,
                "/usr/bin/docker",
                "--host=tcp://sandbox-executor:2376",
                "--tlsverify",
                "--tlscacert=/run/secrets/zubrium-sandbox/ca.pem",
                "--tlscert=/run/secrets/zubrium-sandbox/client.pem",
                "--tlskey=/run/secrets/zubrium-sandbox/client-key.pem",
                "version",
                "--format",
                "{{.Server.Version}} {{.Server.Os}}/{{.Server.Arch}}",
            ],
            timeout=60,
            evidence_name="sandbox-preflight.txt",
        )
        if not mtls.stdout.strip():
            raise AcceptanceError("mTLS Docker API from the product container returned no executor identity")
        stat_lines: list[str] = []
        for label, args in (
            ("host", ["stat", "-c", "%u:%g %a %n", str(STAGING_ROOT), str(STAGING_CHILD), str(PROVIDER_FIXTURE_STAGING)]),
            ("app-container", ["exec", "--user", "1000:1000", app_id, "stat", "-c", "%u:%g %a %n", str(STAGING_ROOT), str(STAGING_CHILD), str(PROVIDER_FIXTURE_STAGING)]),
            ("executor-container", ["exec", executor_id, "stat", "-c", "%u:%g %a %n", str(STAGING_ROOT), str(STAGING_CHILD), str(PROVIDER_FIXTURE_STAGING)]),
        ):
            prefix = ["sudo", "stat"] if label == "host" else ["docker", "--context", self.context]
            if label == "host":
                args = ["-c", "%u:%g %a %n", str(STAGING_ROOT), str(STAGING_CHILD), str(PROVIDER_FIXTURE_STAGING)]
            result = self.command(prefix + args, evidence_name="sandbox-preflight.txt")
            stat_lines.append(f"{label}: {result.stdout.strip()}")
        for line in stat_lines:
            if line.count("1000:1000 700") != 3:
                raise AcceptanceError(f"staging ownership/permissions differ from UID/GID 1000 mode 0700 for all run paths: {line}")
        self.append(
            "sandbox-preflight.txt",
            "\n".join(stat_lines)
            + "\nstartup readiness=204 after full-profile component readiness\n"
            + "The Prerender worker constructor requires its in-container DockerSandbox.Probe proof; startup fails closed when that preflight fails.\n",
        )

        self.env["E2E_ADMIN_URL"] = "http://127.0.0.1:18080"
        self.env["E2E_PUBLIC_URL"] = "http://127.0.0.1:18081"
        self.env["E2E_EXPECTED_BUILD_IDENTITY"] = identity
        self.env["E2E_BOOTSTRAP_CREDENTIAL"] = self.values["OBS_BOOTSTRAP_SECRET"]
        self.env["E2E_RUN_ID"] = self.run_id
        self.env["E2E_DISPOSABLE"] = "1"
        provider_state_file = self.run_root / "feature-provider-state.json"
        self.env["E2E_STATE_FILE"] = str(provider_state_file)
        self.env["E2E_FEATURE_FIXTURE_ROOT"] = str(self.workspace / "tests" / "fixtures" / "feature-providers")
        self.env["E2E_FEATURE_TREE_FIXTURE_ROOT"] = str(self.workspace / "tests" / "fixtures" / "feature-trees")
        self.env["E2E_FEATURE_PROVIDER_LIGHTHOUSE_OUTPUT_FILE"] = str(self.evidence / "feature-provider-lighthouse.json")
        if self.full_browser:
            self.run_full_browser()
            if not self.env.get("WEBSITE_QA_CAPACITY_RPS"):
                self.record_router_smoke()
            return
        self.command(
            [
                str(self.e2e_dir / "node_modules/.bin/playwright"),
                "test",
                "specs/router-disposition.spec.ts",
                "--config",
                str(self.e2e_dir / "playwright.config.ts"),
                "--reporter=list",
            ],
            cwd=self.e2e_dir,
            timeout=900,
            evidence_name="path-only-router-browser-smoke.txt",
        )
        self.record_router_smoke()
        self.run_provider_acceptance(provider_state_file)

    def run_provider_acceptance(self, provider_state_file: Path) -> None:
        self.command(
            ["node", str(self.e2e_dir / "setup.mjs"), "provider-prepare"],
            cwd=self.e2e_dir,
            timeout=180,
            evidence_name="feature-provider-prepare.txt",
        )
        if not provider_state_file.is_file() or provider_state_file.is_symlink() or provider_state_file.stat().st_mode & 0o777 != 0o600:
            raise AcceptanceError("provider setup did not create an exact run-scoped mode-0600 state file")
        provider_state = json.loads(provider_state_file.read_text(encoding="utf-8"))
        if provider_state.get("runId") != self.run_id or not CANONICAL_UUID.fullmatch(str(provider_state.get("fileSetID", ""))):
            raise AcceptanceError("provider preparation returned a different run ID or invalid feature FileSet")

        self.install_provider_config(provider_state["fileSetID"])
        self.restart_product_with_config("feature-import-enabled", "feature-import-readiness.txt")
        self.command(
            ["node", str(self.e2e_dir / "setup.mjs"), "provider-fixtures"],
            cwd=self.e2e_dir,
            timeout=900,
            evidence_name="feature-provider-fixtures.txt",
        )
        provider_state = json.loads(provider_state_file.read_text(encoding="utf-8"))
        pages = provider_state.get("providerPages", [])
        imports = provider_state.get("featureImports", [])
        if provider_state.get("runId") != self.run_id or len(pages) != 2 or len(imports) != 3:
            raise AcceptanceError("provider fixture setup did not create three imports and exactly two run-owned pages")
        self.record(
            "provider-created-resources.json",
            json.dumps(
                {
                    "run_id": self.run_id,
                    "file_set_id": provider_state["fileSetID"],
                    "feature_imports": imports,
                    "pages": pages,
                },
                indent=2,
                sort_keys=True,
            ) + "\n",
        )
        bindings = [
            {"route_id": page["routeID"], "page_snapshot_id": page["snapshotID"], "locale": "en-US"}
            for page in pages
        ]
        self.append(
            "feature-provider-snapshots.txt",
            "scenario=provider snapshot dependency closure\n"
            "input=two pages with primary and secondary placements; both placement manifests require qa-ui-kit@1.0.0\n"
            "expected=each snapshot pins only its two placement features and exactly one qa-ui-kit provider; provider is absent from page placements\n"
            + "\n".join(
                f"page_id={page['pageID']} snapshot_id={page['snapshotID']} route_id={page['routeID']} path={page['path']}"
                for page in pages
            )
            + "\nresult=PASS\ndenominator=2/2 page snapshots\n",
        )

        self.install_provider_config(provider_state["fileSetID"], bindings)
        self.restart_product_with_config("provider-publication-enabled", "provider-publication-readiness.txt")
        self.command(
            ["node", str(self.e2e_dir / "setup.mjs"), "provider-publish"],
            cwd=self.e2e_dir,
            timeout=180,
            evidence_name="feature-provider-publish-request.txt",
        )
        self.command(
            ["node", str(self.e2e_dir / "setup.mjs"), "provider-baseline"],
            cwd=self.e2e_dir,
            timeout=900,
            evidence_name="feature-provider-publication-result.txt",
        )
        provider_state = json.loads(provider_state_file.read_text(encoding="utf-8"))
        self.record(
            "provider-result-targets.json",
            json.dumps(
                {
                    "run_id": self.run_id,
                    "targets": [
                        {
                            "route_id": page["routeID"],
                            "page_id": page["pageID"],
                            "snapshot_id": page["snapshotID"],
                            "path": page["path"],
                            "placeholder_manifest_file_id": page["placeholderManifestID"],
                            "published_manifest_file_id": page["publishedManifestID"],
                        }
                        for page in provider_state["providerPages"]
                    ],
                },
                indent=2,
                sort_keys=True,
            ) + "\n",
        )
        self.env["E2E_HARNESS_DIR"] = str(self.e2e_dir)
        self.command(
            ["bash", str(self.workspace / "tests" / "qa" / "run-feature-provider-e2e.sh")],
            cwd=self.e2e_dir,
            timeout=1200,
            evidence_name="feature-provider-browser-lighthouse.txt",
        )
        self.provider_browser_passed = True
        provider_state = json.loads(provider_state_file.read_text(encoding="utf-8"))
        self.append(
            "feature-provider-scenario.txt",
            "scenario=E2E-FEATURE-PROVIDER-001\n"
            "input=two newly imported placement ZIPs depend on one immutable ui-kit provider ZIP; each of two new pages has both placement packages; each path is bound to one exact publication target\n"
            "expected=both snapshots lock the same provider version/digest/API; both route artifacts render two buttons, share one provider instance per artifact, hydrate with zero JavaScript pageerror events, and activate their exact placement; each route meets Lighthouse acceptance thresholds\n"
            "actual=Feature Import succeeded for all three packages; publication switched both Router locale targets from placeholders; SSR, runtime dependency, hydration, click and Lighthouse threshold assertions passed; Lighthouse audit findings are retained in the report\n"
            "result=PASS\ndenominator=2/2 published pages; Lighthouse=2/2 routes\n",
        )

    def browser_status(self) -> str:
        return ("feature-provider-browser=" +
                ("PASS (2/2 pages; 2/2 Lighthouse routes)" if self.provider_browser_passed else
                 "NOT RUN" if self.env.get("WEBSITE_QA_CAPACITY_RPS") else "NOT PASS"))

    def record_router_smoke(self) -> None:
        # Both browser modes require the exact E2E-ROUTER-006 pass.
        self.router_smoke_passed = True
        self.append(
            "path-only-router-browser-smoke.txt",
            "scenario=E2E-ROUTER-006\ninput=Core file route at /qa; requests use distinct Host and X-Forwarded-Host values\nexpected=the same configured path returns 200 for both hosts, while an unconfigured child path returns 404\nresult=PASS\ndenominator=1/1 Compose route smoke\n",
        )

    def run_full_browser(self) -> None:
        state_file = self.run_root / "browser-state.json"
        identities = json.loads((self.run_root / "service-identities.json").read_text(encoding="utf-8"))
        forms_id = identities["serviceCredentials"]["forms"]["id"]
        if not CANONICAL_UUID.fullmatch(forms_id) or state_file.exists() or state_file.is_symlink():
            raise AcceptanceError("browser state or Forms service identity is invalid")
        self.env.update({
            "E2E_STATE_FILE": str(state_file),
            "E2E_DISPOSABLE": "1",
            "E2E_FORMS_SERVICE_PRINCIPAL_ID": forms_id,
            "E2E_LIGHTHOUSE_OUTPUT_FILE": str(self.evidence / "lighthouse-ui-pol-004.json"),
            "GOWORK": "off",
        })

        def setup(mode: str) -> None:
            self.command(["node", "setup.mjs", mode], cwd=self.e2e_dir,
                         timeout=900, evidence_name=f"browser-setup-{mode}.txt")

        setup("prepare")
        if not state_file.is_file() or state_file.is_symlink():
            raise AcceptanceError("browser setup did not create its private state")
        state_file.chmod(0o600)
        state = json.loads(state_file.read_text(encoding="utf-8"))
        if state.get("runId") != self.run_id:
            raise AcceptanceError("browser state belongs to another run")
        self.install_provider_config(state["fileSetID"])
        self.restart_product_with_config("browser-import", "browser-import-readiness.txt")
        setup("fixtures")
        state = json.loads(state_file.read_text(encoding="utf-8"))
        self.install_browser_config(state)
        self.restart_product_with_config("browser-publication", "browser-publication-readiness.txt")
        loader = self.command(["go", "test", "-v", "-count=1", "-run", "^TestLoaderRestart$/^LOADER-005$", "."],
                              cwd=self.e2e_dir, timeout=300, evidence_name="browser-loader-restart.txt")
        if "--- PASS: TestLoaderRestart/LOADER-005" not in loader.stdout:
            raise AcceptanceError("Loader restart did not report its exact PASS")
        setup("baseline")
        if self.env.get("WEBSITE_QA_CAPACITY_RPS"):
            self.append("preflight-manifest.txt",
                        f"product_capacity_state={state_file} (private run-owned fixture)\n"
                        f"product_capacity_output={self.evidence / 'product-capacity.json'}\n"
                        "product_capacity_endpoints=127.0.0.1:18080,127.0.0.1:18081\n"
                        "product_capacity_resources=run-owned form sessions, submit route and uploads\n")
            capacity_env = {**self.env, "WEBSITE_QA_CAPACITY_OUTPUT": str(self.evidence / "product-capacity.json")}
            self.command([sys.executable, str(ROOT / "tests/qa/product_capacity.py")],
                         env=capacity_env, timeout=900, evidence_name="product-capacity-run.txt")
            return  # Capacity runs have their own acceptance scope.
        run_web038(self, state, state_file)
        self.web038_passed = True
        expected = set("""E2E-PUB-001 WEB-030 CONTENT-005 CONTENT-006 E2E-MEDIA-001
            E2E-RET-001 E2E-LOC-001 E2E-DESIGN-001 E2E-DESIGN-002 DESIGN-008
            E2E-ROUTER-006 E2E-ROUTER-PATH-003 E2E-ROUTER-PATH-004
            E2E-ROUTER-PATH-005 E2E-ROUTER-PATH-006 E2E-FORMS-001
            FORMS-005 FORMS-LIVE-007 FORMS-LIVE-008 FORMS-LIVE-009
            UI-POL-001 UI-POL-002 UI-POL-003 UI-POL-004 UI-POL-005 UI-POL-006
            UI-POL-007 UI-POL-008 UI-POL-010 UI-POL-011 UI-POL-012 UI-POL-013""".split())
        result = self.command(
            ["go", "test", "-v", "-count=1", "-timeout=70m", "-skip",
             "^(TestLoaderRestart|TestFormsRestartRecovery)$", "./..."],
            cwd=self.e2e_dir, timeout=4300, evidence_name="browser-ledger.txt", check=False,
        )
        passed, missing = browser_ledger_counts(result.stdout, expected)
        expected_count = len(expected) + 2
        self.record("browser-scenario-results.txt",
                    f"expected={expected_count}\npassed={passed}\n"
                    f"unique_scenario_ids={len(expected)}\n"
                    f"missing={','.join(missing) or 'none'}\ngo_test_exit={result.returncode}\n")
        if result.returncode or missing:
            # Report only scenario failure summaries and source locations. Full
            # Playwright output can contain request headers and session data.
            diagnostics = []
            for line in result.stdout.splitlines():
                if re.match(r"^\s*FAIL [A-Z0-9-]+(?:\s|$)", line) or re.match(
                    r"^\s*(?:Error:|Expected:|Received:|Locator:|at .*\.spec\.ts:\d+)", line
                ):
                    diagnostics.append(self.redact(line.strip())[:400])
            raise AcceptanceError(
                f"browser ledger failed, missing exact PASS: {missing}\n"
                + "\n".join(diagnostics[-60:])
            )
        self.full_browser_passed = True
    def run_prerender_worker_acceptance(self) -> None:
        if not re.fullmatch(r"sha256:[a-f0-9]{64}", self.image_id):
            raise AcceptanceError("Prerender worker acceptance has no immutable image ID")
        config = json.loads(self.compose("config", "--format", "json", timeout=60).stdout)
        runner_environment = config.get("services", {}).get("prerender-qa-runner", {}).get("environment", {})
        if runner_environment.get("WEBSITE_QA_PRERENDER_IMAGE") != self.image_id:
            raise AcceptanceError("Prerender QA runner resolved a different image from the one built in this run")
        self.compose(
            "run", "--rm", "--no-deps", "prerender-qa-runner", timeout=1200,
            evidence_name="prerender-worker-shell-acceptance.txt",
        )
        self.append(
            "prerender-worker-shell-acceptance.txt",
            "scenario=PRERENDER-WORKER-LIFECYCLE\n"
            "input=exact route plan pinned to document, layout, article and button features with a shared library\n"
            "expected=production DockerWorker uses the run-scoped mTLS executor and immutable image; artifact retains the input digest, feature markup hydrates, replay is stable and cancellation writes no manifest\n"
            "result=PASS\ndenominator=1/1 mTLS Docker worker lifecycle scenario\n",
        )

    def record_runtime_failure(self) -> None:
        if not self.context_created or not self.compose_definition_ready:
            return
        try:
            # The exact run-owned product container is sufficient and avoids
            # Compose configuration parsing while collecting failure evidence.
            result = self.command(["docker", "--context", self.context, "logs",
                                   f"{self.project}-zubrium-obs-1"], timeout=60, check=False)
            self.record("compose-runtime-logs.txt", result.stdout)
            # Only the fixed, bounded archive/media diagnostic is exposed in CI.
            lines = archive_diagnostics(result.stdout)
            self.record("archive-diagnostics.txt", f"log_capture_exit={result.returncode}\n"
                        f"log_lines={len(result.stdout.splitlines())}\nmatching_lines={len(lines)}\n"
                        + "\n".join(lines[-40:]) + "\n")
        except Exception as error:  # evidence collection must not mask cleanup
            self.record("compose-runtime-logs.txt", f"log capture failed: {error}\n")

    def remove_staging(self) -> None:
        if not self.staging_created:
            return
        self.command(["sudo", "python3", "-c", staging_cleanup_script(), str(STAGING_ROOT), self.run_id])
        if STAGING_ROOT.exists() or STAGING_ROOT.is_symlink():
            raise AcceptanceError("staging root remains after exact run-owned cleanup")

    def cleanup(self) -> None:
        outcomes: list[str] = []
        if self.failure:
            try:
                self.record_runtime_failure()
            except Exception as error:
                self.cleanup_errors.append(f"runtime evidence capture: {error}")

        if self.compose_resources_started and self.compose_definition_ready and self.context_created:
            down = self.compose("down", "--volumes", "--remove-orphans", "--timeout", "30", timeout=180, check=False, evidence_name="cleanup-commands.txt")
            outcomes.append(f"compose_down_exit={down.returncode}")
            project_containers = self.command(
                ["docker", "--context", self.context, "ps", "--all", "--quiet", "--filter", f"label=com.docker.compose.project={self.project}"],
                check=False,
            ).stdout.split()
            if project_containers:
                removed = self.command(["docker", "--context", self.context, "rm", "--force", *project_containers], check=False)
                outcomes.append(f"remaining_project_containers_removed_exit={removed.returncode}")
            for network in (f"{self.project}_default",):
                found = self.command(["docker", "--context", self.context, "network", "inspect", network], check=False)
                if found.returncode == 0:
                    removed = self.command(["docker", "--context", self.context, "network", "rm", network], check=False)
                    outcomes.append(f"network_{network}_remove_exit={removed.returncode}")
            for volume in (f"{self.project}_openobserve-data", f"{self.project}_sandbox-executor-data"):
                found = self.command(["docker", "--context", self.context, "volume", "inspect", volume], check=False)
                if found.returncode == 0:
                    removed = self.command(["docker", "--context", self.context, "volume", "rm", volume], check=False)
                    outcomes.append(f"volume_{volume}_remove_exit={removed.returncode}")

            for image, was_present in self.image_inventory.items():
                if was_present is not None:
                    continue
                present = self.command(["docker", "--context", self.context, "image", "inspect", image], check=False)
                if present.returncode == 0:
                    removed = self.command(["docker", "--context", self.context, "image", "rm", "--", image], check=False)
                    outcomes.append(f"image_{image}_remove_exit={removed.returncode}")

            containers_left = self.command(
                ["docker", "--context", self.context, "ps", "--all", "--quiet", "--filter", f"label=com.docker.compose.project={self.project}"],
                check=False,
            ).stdout.split()
            networks_left = self.command(["docker", "--context", self.context, "network", "inspect", f"{self.project}_default"], check=False)
            volumes_left = [
                volume
                for volume in (f"{self.project}_openobserve-data", f"{self.project}_sandbox-executor-data")
                if self.command(["docker", "--context", self.context, "volume", "inspect", volume], check=False).returncode == 0
            ]
            images_left = [
                image
                for image, was_present in self.image_inventory.items()
                if was_present is None and self.command(["docker", "--context", self.context, "image", "inspect", image], check=False).returncode == 0
            ]
            for key, leftovers in (("project_containers", containers_left), ("project_network", networks_left.returncode == 0), ("project_volumes", volumes_left), ("run_images", images_left)):
                if leftovers:
                    self.cleanup_errors.append(f"{key} remain: {leftovers}")
            outcomes.extend(
                [
                    f"project_containers_remaining={len(containers_left)}",
                    f"project_network_remaining={'yes' if networks_left.returncode == 0 else 'no'}",
                    f"project_volumes_remaining={','.join(volumes_left) if volumes_left else 'none'}",
                    f"run_images_remaining={','.join(images_left) if images_left else 'none'}",
                ]
            )
        else:
            outcomes.append("compose_resources_created=no")

        try:
            self.remove_staging()
            outcomes.append(f"staging_root_remaining={'yes' if STAGING_ROOT.exists() else 'no'}")
        except Exception as error:
            self.cleanup_errors.append(f"staging: {error}")

        if self.context_created:
            context_env = self.env.copy()
            context_env.pop("DOCKER_CONTEXT", None)
            removed = self.command(["docker", "context", "rm", "--force", self.context], env=context_env, check=False)
            outcomes.append(f"docker_context_remove_exit={removed.returncode}")
            if removed.returncode != 0:
                self.cleanup_errors.append("run-scoped Docker context was not removed")

        if self.task_root_created:
            marker = self.run_root / ".run-id"
            if not marker.is_file() or marker.read_text(encoding="utf-8").strip() != self.run_id:
                self.cleanup_errors.append("private task root sentinel is missing or mismatched; root was preserved")
            else:
                cleanup_script = (
                    "import pathlib,shutil,sys; p=pathlib.Path(sys.argv[1]); parent=pathlib.Path(sys.argv[2]).resolve(); "
                    "assert p.parent.resolve()==parent and p.name=='website-engine-'+sys.argv[3]; "
                    "assert not p.is_symlink() and p.is_dir(); m=p/'.run-id'; "
                    "assert m.is_file() and not m.is_symlink() and m.read_text().strip()==sys.argv[3]; shutil.rmtree(p)"
                )
                removed = self.command(["sudo", "python3", "-c", cleanup_script, str(self.run_root), str(self.runner_temp), self.run_id], check=False)
                if removed.returncode != 0:
                    self.cleanup_errors.append("private task root cleanup failed; run-owned path was preserved")
                if self.run_root.exists() or self.run_root.is_symlink():
                    self.cleanup_errors.append("private task root remains after exact cleanup")
            outcomes.append(f"private_task_root_remaining={'yes' if self.run_root.exists() or self.run_root.is_symlink() else 'no'}")
        else:
            outcomes.append("private_task_root_created=no")

        for port, label in PORTS.items():
            if loopback_port_is_listening(port):
                outcomes.append(f"port_{port}_{label}=listener-active")
                self.cleanup_errors.append(f"loopback port {port} still has an active listener")
            else:
                outcomes.append(f"port_{port}_{label}=no-listener")

        status = "PASS" if not self.cleanup_errors else "FAIL"
        gate_pass = self.failure is None and status == "PASS"
        gate_status = "PASS (1/1)" if gate_pass else "NOT PASS"
        status_text = (
            f"DEPLOY-COMPOSE-001={gate_status}\n"
            f"path-only-router-smoke={'PASS (1/1)' if self.router_smoke_passed else 'NOT RUN' if self.env.get('WEBSITE_QA_CAPACITY_RPS') else 'NOT PASS'}\n"
            f"{self.browser_status()}\n"
            f"full-browser-ledger={'PASS' if self.full_browser_passed else 'NOT PASS' if self.full_browser and not self.env.get('WEBSITE_QA_CAPACITY_RPS') else 'NOT RUN'}\n"
            f"WEB-038={'PASS (1/1)' if self.web038_passed else 'NOT PASS' if self.full_browser and not self.env.get('WEBSITE_QA_CAPACITY_RPS') else 'NOT RUN'}\n"
            f"cleanup={status}\n"
        )
        if self.failure:
            status_text += f"failure={self.failure}\n"
        if self.cleanup_errors:
            status_text += "cleanup_errors:\n" + "\n".join(self.cleanup_errors) + "\n"
        self.record("status.txt", status_text)
        text = "cleanup_verification=" + status + "\n" + "\n".join(outcomes) + "\n"
        if self.cleanup_errors:
            text += "errors:\n" + "\n".join(self.cleanup_errors) + "\n"
        self.record("cleanup-verification.txt", text)

        summary = (
            f"### Compose QA {self.run_id}\n\n"
            f"- Deployment gate: {gate_status}\n"
            f"- Cleanup: {status}\n"
            f"- Evidence: `{self.evidence.relative_to(self.workspace)}`\n"
        )
        summary_file = os.environ.get("GITHUB_STEP_SUMMARY")
        if summary_file:
            with Path(summary_file).open("a", encoding="utf-8") as output:
                output.write(summary)

    def run(self) -> int:
        try:
            self.preflight()
            self.create_private_inputs()
            self.prepare_browser()
            self.prepare_staging()
            self.compose("config", "--quiet", timeout=60, evidence_name="compose-config-check.txt")
            summary = self.compose_config_summary()
            self.record("compose-resolved-resources.json", json.dumps(summary, indent=2, sort_keys=True) + "\n")
            executor_id = self.start_dependencies()
            if executor_id:
                self.append("compose-dependencies-start.txt", f"sandbox_executor_container_id={executor_id}\n")
            self.provision_shard_databases()
            self.build_and_check_product()
            self.run_sandbox_probe(executor_id)
            self.run_prerender_worker_acceptance()
            self.run_smoke(executor_id)
            self.failure = None
            return_code = 0
        except Exception as error:
            self.failure = f"phase={self.phase} {type(error).__name__}: {error}"
            self.record_coordinator_diagnostics()
            self.record("status.txt", f"DEPLOY-COMPOSE-001=NOT PASS\nreason={self.failure}\n")
            print(self.failure, file=sys.stderr)
            return_code = 1
        finally:
            self.cleanup()
        return 1 if self.cleanup_errors else return_code


def main() -> int:
    try:
        if os.environ.get("WEBSITE_QA_FULL_BROWSER") == "1":
            runner = ComposeAcceptance()
        else:
            # The supported product fixture is the feature tree. Keep the
            # Compose entry point and the dedicated tree gate on the same
            # implementation rather than importing obsolete v1 packages.
            spec = importlib.util.spec_from_file_location("feature_tree_acceptance", ROOT / "tests/qa/run-feature-tree-sandbox.py")
            if spec is None or spec.loader is None:
                raise AcceptanceError("Cannot load the feature-tree Compose runner")
            tree = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(tree)
            runner = tree.FeatureTreeAcceptance()
    except Exception as error:
        print(f"compose acceptance initialization failed: {error}", file=sys.stderr)
        return 1
    return runner.run()


if __name__ == "__main__":
    raise SystemExit(main())
