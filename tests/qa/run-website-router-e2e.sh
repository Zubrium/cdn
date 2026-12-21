#!/usr/bin/env bash
# Live Website/Router publication and retirement E2E runner.
# It builds and serves a private checkout copy, verifies the target from that
# copy, runs real Playwright scenarios, and removes only resources it created.
set -euo pipefail
export GIT_OPTIONAL_LOCKS=0

usage() {
	printf 'usage: %s\n' "${0##*/}" >&2
}

fail() {
	printf 'run-website-router-e2e: %s\n' "$*" >&2
	exit 1
}

[ "$#" -eq 0 ] || { usage; exit 64; }

for tool in python3 docker git make go node npm pnpm lsof shasum; do
	command -v "$tool" >/dev/null 2>&1 || fail "required tool is missing: $tool"
done
docker_bin=$(command -v docker)
docker_context=${DOCKER_CONTEXT:-}
[[ "$docker_context" =~ ^[A-Za-z0-9_.-]+$ ]] || fail "set DOCKER_CONTEXT to the verified disposable Docker context"
[[ "$docker_context" != default ]] || fail "default Docker context is forbidden for destructive QA"
export DOCKER_CONTEXT="$docker_context"
[[ ${WEBSITE_QA_PRERENDER_IMAGE:-} =~ ^([^@[:space:]]+@)?sha256:[a-f0-9]{64}$ ]] ||
	fail "set WEBSITE_QA_PRERENDER_IMAGE to a locally built digest-pinned prerender image"
docker image inspect "$WEBSITE_QA_PRERENDER_IMAGE" >/dev/null || fail "prerender image is not available locally"
[[ ${WEBSITE_QA_MEDIA_IMAGE:-} =~ ^([^@[:space:]]+@)?sha256:[a-f0-9]{64}$ ]] ||
	fail "set WEBSITE_QA_MEDIA_IMAGE to a locally available digest-pinned media image"
docker image inspect "$WEBSITE_QA_MEDIA_IMAGE" >/dev/null || fail "media image is not available locally"
case "$(uname -m)" in
	arm64|aarch64) sandbox_platform=linux/arm64 ;;
	x86_64|amd64) sandbox_platform=linux/amd64 ;;
	*) fail "unsupported host architecture for the pinned prerender image" ;;
esac


script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
root=$(CDPATH= cd -- "$script_dir/../.." && pwd -P)
[ -f "$root/go.work" ] || fail "repository root not found: $root"

tmp_root=${TMPDIR:-/tmp}
[ -d "$tmp_root" ] || fail "TMPDIR does not exist: $tmp_root"
tmp_root=$(CDPATH= cd -- "$tmp_root" && pwd -P) || fail "cannot resolve TMPDIR"
for name in WEBSITE_QA_SANDBOX_DOCKER_HOST WEBSITE_QA_SANDBOX_DOCKER_CA_FILE \
	WEBSITE_QA_SANDBOX_DOCKER_CLIENT_CERT_FILE WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE; do
	[[ -n "${!name:-}" ]] || fail "set run-scoped mTLS executor input $name"
done

# sanitized DOCKER_CONFIG for public image pulls in headless shells
docker_config_dir=${WEBSITE_E2E_DOCKER_CONFIG_DIRECTORY:-}
if [ -n "$docker_config_dir" ]; then
	case "$docker_config_dir/" in
		"$tmp_root"/*) ;;
		*) fail "run Docker config directory must be below TMPDIR" ;;
	esac
	[ ! -e "$docker_config_dir" ] && [ ! -L "$docker_config_dir" ] || fail "run Docker config directory already exists"
	mkdir -m 700 "$docker_config_dir" || fail "cannot create run Docker config dir"
else
	docker_config_dir=$(mktemp -d "$tmp_root/website-e2e-docker-config.XXXXXX") || fail "cannot create Docker config dir"
fi
chmod 700 "$docker_config_dir"
python3 - "$docker_config_dir/config.json" <<'PY' || fail "cannot create sanitized Docker config"
import json, os, pathlib, sys
target = pathlib.Path(sys.argv[1])
source = pathlib.Path(os.environ.get("DOCKER_CONFIG", pathlib.Path.home() / ".docker")) / "config.json"
cfg = {}
if source.is_file():
    try:
        cfg = json.loads(source.read_text(encoding="utf-8"))
    except Exception:
        cfg = {}
for key in ("credsStore", "credHelpers"):
    cfg.pop(key, None)
cfg["auths"] = {}
target.write_text(json.dumps(cfg), encoding="utf-8")
PY
for link in cli-plugins contexts; do
	src="$HOME/.docker/$link"
	[ -e "$src" ] && ln -s "$src" "$docker_config_dir/$link"
done
export DOCKER_CONFIG="$docker_config_dir"

run_id=${WEBSITE_E2E_RUN_ID:-"e2e-$(date -u +%Y%m%dT%H%M%SZ)-$(python3 -c 'import secrets;print(secrets.token_hex(3))')"}
[[ "$run_id" =~ ^[a-z0-9-]{1,28}$ ]] || fail "invalid run ID"
evidence_dir="$root/output/e2e/$run_id"
mkdir -p "$root/output/e2e"
mkdir "$evidence_dir" || fail "run evidence directory already exists"
chmod 700 "$evidence_dir"
run_dir=${WEBSITE_E2E_RUN_DIRECTORY:-}
if [ -n "$run_dir" ]; then
	case "$run_dir/" in
		"$tmp_root"/*) ;;
		*) fail "E2E run directory must be below TMPDIR" ;;
	esac
	[ ! -e "$run_dir" ] && [ ! -L "$run_dir" ] || fail "E2E run directory already exists"
	mkdir -m 700 "$run_dir" || fail "cannot create E2E run directory"
else
	run_dir=$(mktemp -d "$tmp_root/website-router-e2e.XXXXXX") || fail "cannot create run directory"
fi
chmod 700 "$run_dir"
run_tmp_dir="$run_dir/tmp"
mkdir -p "$run_tmp_dir"
playwright_browsers_path=${PLAYWRIGHT_BROWSERS_PATH:-"$run_dir/playwright-browsers"}
mkdir -p "$playwright_browsers_path"
export PLAYWRIGHT_BROWSERS_PATH="$playwright_browsers_path"
state_file="$run_dir/state.json"
env_file="$tmp_root/website-qa-${run_id}.env"
[ ! -e "$env_file" ] && [ ! -L "$env_file" ] || fail "run environment already exists"
docker_cleanup_required=0
server_pid=''
proxy_pid=''
cache_proxy_pid=''

cleanup() {
	status=$?
	trap - EXIT HUP INT TERM
	if [ "${KEEP_E2E_ON_FAIL:-0}" = "1" ] && [ "$status" -ne 0 ]; then
		printf '==> keeping E2E run %s for debugging (run_dir=%s)
' "$run_id" "$run_dir" >&2
		exit "$status"
	fi
	if [ -n "$server_pid" ]; then
		kill "$server_pid" >/dev/null 2>&1 || true
		wait "$server_pid" 2>/dev/null || true
	fi
	if [ -n "$proxy_pid" ]; then
		kill "$proxy_pid" >/dev/null 2>&1 || true
		wait "$proxy_pid" 2>/dev/null || true
	fi
	if [ -n "$cache_proxy_pid" ]; then
		kill "$cache_proxy_pid" >/dev/null 2>&1 || true
		wait "$cache_proxy_pid" 2>/dev/null || true
	fi
	if [ "$docker_cleanup_required" -eq 1 ]; then
		"$docker_bin" logs "website-qa-$run_id-postgres-1" >"$evidence_dir/postgres.log" 2>&1 || true
		"$docker_bin" logs "website-qa-$run_id-minio-1" >"$evidence_dir/minio.log" 2>&1 || true
		TMPDIR="$tmp_root" "$root/tests/qa/docker/down.sh" "$run_id" >/dev/null 2>&1 || true
	fi
	if [ -n "$env_file" ] && [ -f "$env_file" ]; then
		chmod 600 "$env_file" 2>/dev/null || true
		rm -f "$env_file" || true
	fi
	if [ -n "$docker_config_dir" ] && [ -d "$docker_config_dir" ]; then
		rm -rf "$docker_config_dir" || true
	fi
	rm -rf "$run_dir" || true
	exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

pick_port() {
	python3 - <<'PY'
import socket
with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as sock:
    sock.bind(("127.0.0.1", 0))
    print(sock.getsockname()[1])
PY
}

admin_port=${WEBSITE_E2E_ADMIN_PORT:-$(pick_port)}
public_port=${WEBSITE_E2E_PUBLIC_PORT:-$(pick_port)}
pg_port=${WEBSITE_E2E_PG_PORT:-$(pick_port)}
s3_port=${WEBSITE_E2E_S3_PORT:-$(pick_port)}
s3_console_port=${WEBSITE_E2E_S3_CONSOLE_PORT:-$(pick_port)}
for port in "$admin_port" "$public_port" "$pg_port" "$s3_port" "$s3_console_port"; do
	case "$port" in
		''|*[!0-9]*) fail "invalid allocated port: $port" ;;
	esac
done
[ "$admin_port" -ne "$public_port" ] || fail "admin and public ports collide"

printf '==> E2E run %s (evidence: %s)\n' "$run_id" "${evidence_dir#"$root"/}"

proxy_port=${WEBSITE_E2E_PROXY_PORT:-$(pick_port)}
case "$proxy_port" in ''|*[!0-9]*) fail "invalid allocated port: $proxy_port" ;; esac
for allocated_port in "$admin_port" "$public_port" "$pg_port" "$s3_port" "$s3_console_port"; do
	[ "$proxy_port" -ne "$allocated_port" ] || fail "S3 proxy port $proxy_port collides with $allocated_port"
done
cache_proxy_port=${WEBSITE_E2E_CACHE_PROXY_PORT:-}
otlp_endpoint=${WEBSITE_E2E_OTLP_ENDPOINT:-}
if [ -n "$otlp_endpoint" ]; then
	observability_mode=otel
	[ -n "${ZUBRIUM_E2E_OTLP_HEADERS:-}" ] || fail "set ZUBRIUM_E2E_OTLP_HEADERS when OTLP mode is enabled"
	python3 - "$otlp_endpoint" <<'PY' || fail "WEBSITE_E2E_OTLP_ENDPOINT must be a loopback HTTP endpoint"
from urllib.parse import urlsplit
import sys

value = urlsplit(sys.argv[1])
if value.scheme != "http" or value.hostname not in {"127.0.0.1", "localhost"} or not value.port or value.path not in {"", "/"} or value.query or value.fragment or value.username or value.password:
    raise SystemExit(1)
PY
else
	observability_mode=file
fi
if [ -n "$cache_proxy_port" ]; then
	command -v nginx >/dev/null 2>&1 || fail "nginx is required for CACHE-009"
	case "$cache_proxy_port" in *[!0-9]*) fail "invalid cache proxy port" ;; esac
	[ "$cache_proxy_port" -ge 1024 ] && [ "$cache_proxy_port" -le 65535 ] || fail "invalid cache proxy port"
	for allocated_port in "$admin_port" "$public_port" "$pg_port" "$s3_port" "$s3_console_port" "$proxy_port" 8080 5173 55432; do
		[ "$cache_proxy_port" -ne "$allocated_port" ] || fail "caching proxy port collides with $allocated_port"
	done
	if lsof -nP -iTCP:"$cache_proxy_port" -sTCP:LISTEN; then
		fail "caching proxy port is in use"
	fi
fi

# Keep a non-secret inventory of every destructive-QA target next to its evidence.
resources_file="$evidence_dir/resources.txt"
resource_run_id=$(printf '%s' "$run_id" | tr '[:upper:]' '[:lower:]')
cat >"$resources_file" <<EOF
run_id=$run_id
compose_project=website-qa-$resource_run_id
compose_network=website-qa-${resource_run_id}_default
postgres_container=website-qa-$resource_run_id-postgres-1
postgres_host=127.0.0.1
postgres_port=$pg_port
postgres_databases=postgres,zubrium_core_qa_platform,zubrium_core_qa_core,zubrium_core_qa_bootstrap,zubrium_core_qa_manager_race,zubrium_core_qa_credential_race,zubrium_core_qa_groups,zubrium_core_qa_schema,zubrium_core_qa_dirty,zubrium_core_qa_data,zubrium_core_qa_runtime_role,zubrium_core_qa_cache_invalidation_reconnect,zubrium_core_qa_coordinator,zubrium_core_qa_class_claim,zubrium_core_qa_isolated_pools,zubrium_core_qa_coordinator_workflow,zubrium_core_qa_workflow_race,zubrium_core_qa_children,zubrium_core_qa_cancel,zubrium_core_qa_stale_capability,zubrium_core_qa_retry,zubrium_core_qa_join,zubrium_core_qa_delayed,zubrium_core_qa_restart,zubrium_core_qa_restart_pending,zubrium_core_qa_takeover,zubrium_core_qa_retention,zubrium_core_qa_dependency,zubrium_core_qa_dependency_wait,zubrium_core_qa_exhausted,zubrium_core_qa_coordinator_lifecycle,zubrium_core_qa_owner_result_$run_id
postgres_data=/var/lib/postgresql/data (tmpfs)
web038_trigger_schema=qa_${resource_run_id//-/_} (fault-injection schema in zubrium_core_qa_platform; removed before full-profile recovery restart)
run_directory=$run_dir
run_state_file=$state_file
playwright_browser_path=$playwright_browsers_path
minio_container=website-qa-$resource_run_id-minio-1
minio_host=127.0.0.1
minio_api_port=$s3_port
minio_console_port=$s3_console_port
minio_bucket=zubrium-core-qa-$run_id
minio_data=/data (tmpfs)
admin_listener_port=$admin_port
public_router_listener_port=$public_port
s3_boundary_proxy_port=$proxy_port
caching_proxy_port=${cache_proxy_port:-disabled}
caching_proxy_path=$run_dir/nginx
observability_mode=$observability_mode
otlp_endpoint=${otlp_endpoint:-disabled}
checkout_path=$run_dir/checkout
staging_root=$run_dir/staging
private_tmp_directory=$run_tmp_dir
forms_service_env_file=$run_dir/forms-service.env
private_env_file=$env_file
temporary_docker_config=$docker_config_dir
sandbox_executor_endpoint=${WEBSITE_QA_SANDBOX_DOCKER_HOST}
sandbox_executor_tls_sources=$(dirname "$WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE")
cleanup=run-scoped docker compose down --volumes --remove-orphans; remove this run's env, Docker config and temporary directory
EOF
chmod 600 "$resources_file"

cat "$resources_file"
printf '==> starting disposable PostgreSQL and S3\n'
# Compose may create the network or one service and then fail during health
# checks. Mark the exact run as owned before invoking `up.sh` so cleanup still
# tears down any partial stack created by this invocation.
docker_cleanup_required=1
WEBSITE_TEST_RUN_ID="$run_id" \
WEBSITE_TEST_MEDIA_IMAGE="$WEBSITE_QA_MEDIA_IMAGE" \
WEBSITE_QA_SANDBOX_DOCKER_HOST="$WEBSITE_QA_SANDBOX_DOCKER_HOST" \
WEBSITE_QA_SANDBOX_DOCKER_CA_FILE="$WEBSITE_QA_SANDBOX_DOCKER_CA_FILE" \
WEBSITE_QA_SANDBOX_DOCKER_CLIENT_CERT_FILE="$WEBSITE_QA_SANDBOX_DOCKER_CLIENT_CERT_FILE" \
WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE="$WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE" \
QA_PG_PORT="$pg_port" \
QA_S3_API_PORT="$s3_port" \
QA_S3_CONSOLE_PORT="$s3_console_port" \
	"$root/tests/qa/docker/up.sh" >"$evidence_dir/docker-up.log" 2>&1 || {
		cat "$evidence_dir/docker-up.log" >&2
		fail "disposable stack failed to start"
	}
env_file="$tmp_root/website-qa-${run_id}.env"
[ -f "$env_file" ] || fail "private environment file was not created"
chmod 600 "$env_file"

set -a
# shellcheck disable=SC1090
. "$env_file"
set +a

printf '==> starting S3 private-boundary proxy\n'
E2E_S3_UPSTREAM="$WEBSITE_TEST_S3_ENDPOINT" \
E2E_S3_BUCKET="$WEBSITE_TEST_S3_BUCKET" \
E2E_S3_PROXY_PORT="$proxy_port" \
E2E_S3_PROXY_LOG="$evidence_dir/s3-proxy.log" \
	python3 "$root/tests/e2e/s3-boundary-proxy.py" \
	>"$evidence_dir/s3-proxy.log" 2>&1 &
proxy_pid=$!
python3 - "$proxy_port" <<'PY' || fail "S3 boundary proxy did not become ready"
import http.client
import socket
import sys
import time

port = int(sys.argv[1])
deadline = time.monotonic() + 30
while time.monotonic() < deadline:
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=1):
            raise SystemExit(0)
    except OSError:
        time.sleep(0.2)
raise SystemExit(1)
PY
config_s3_endpoint="http://127.0.0.1:$proxy_port"

if [ -n "${WEBSITE_E2E_BOOTSTRAP_CREDENTIAL:-}" ]; then
	credential=$WEBSITE_E2E_BOOTSTRAP_CREDENTIAL
	[[ ${#credential} -ge 32 && "$credential" != *[$'\r\n']* ]] || fail "WEBSITE_E2E_BOOTSTRAP_CREDENTIAL must be at least 32 characters without line breaks"
else
	credential="e2e-${run_id}-$(python3 -c 'import secrets;print(secrets.token_hex(24))')"
fi
export ZUBRIUM_E2E_SERVICE_CREDENTIAL="$credential"
export E2E_BOOTSTRAP_CREDENTIAL="$credential"
unset credential
unset WEBSITE_E2E_BOOTSTRAP_CREDENTIAL

printf '==> preparing separate checkout\n'
"$root/tests/qa/browser/prepare-checkout.sh" "$run_dir/checkout" \
	>"$evidence_dir/prepare-checkout.log" 2>&1 || {
		cat "$evidence_dir/prepare-checkout.log" >&2
		fail "separate checkout preparation failed"
	}
checkout="$run_dir/checkout"
[ -x "$checkout/bin/zubrium" ] || [ ! -e "$checkout/bin" ] || true

printf '==> building Admin assets in the copy\n'
(
	cd "$checkout/frontend"
	pnpm install --frozen-lockfile
	pnpm --filter @website-engine/admin build
) >"$evidence_dir/frontend-build.log" 2>&1 || {
	tail -n 40 "$evidence_dir/frontend-build.log" >&2
	fail "Admin asset build failed in the copy"
}

printf '==> building full product binary in the copy\n'
(
	cd "$checkout"
	make -C main generate-profiles
	mkdir -p bin
	go build -tags=full -o "$checkout/bin/zubrium" ./main/cmd/zubrium
) >"$evidence_dir/product-build.log" 2>&1 || {
	tail -n 40 "$evidence_dir/product-build.log" >&2
	fail "product build failed in the copy"
}

printf '==> installing standalone Playwright harness\n'
if [ "${WEBSITE_E2E_REUSE_INSTALLED_DEPENDENCIES:-0}" = "1" ]; then
	e2e_node_modules_source="$root/tests/e2e/node_modules"
	e2e_node_modules_target="$checkout/tests/e2e/node_modules"
	[ -d "$e2e_node_modules_source" ] && [ ! -L "$e2e_node_modules_source" ] ||
		fail "requested existing E2E dependency tree is not a regular directory"
	[ ! -e "$e2e_node_modules_target" ] && [ ! -L "$e2e_node_modules_target" ] ||
		fail "isolated checkout unexpectedly contains E2E dependencies"
	cmp -s "$root/tests/e2e/package-lock.json" "$checkout/tests/e2e/package-lock.json" ||
		fail "E2E package lock differs between source and isolated checkout"
	if ! python3 - "$e2e_node_modules_source/.package-lock.json" "$root/tests/e2e/package-lock.json" \
		>"$evidence_dir/npm-dependency-lock-check.log" 2>&1 <<'PY'
import json, pathlib, sys
installed = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
locked = json.loads(pathlib.Path(sys.argv[2]).read_text(encoding="utf-8"))
actual_packages = installed.get("packages", {})
locked_packages = locked.get("packages", {})
if installed.get("lockfileVersion") != locked.get("lockfileVersion"):
    raise SystemExit("installed lockfile version differs")
actual_paths = {path for path in actual_packages if path}
locked_paths = {path for path in locked_packages if path}
if actual_paths != locked_paths:
    raise SystemExit("installed package paths differ")
for path in locked_paths:
    item = locked_packages[path]
    if actual_packages[path].get("version") != item.get("version"):
        raise SystemExit("installed package version differs at " + path)
PY
	then
		cat "$evidence_dir/npm-dependency-lock-check.log" >&2 || true
		fail "existing E2E dependency tree does not match the current package lock"
	fi
	if [ "$(uname -s)" = "Darwin" ]; then
		/bin/cp -c -R -p "$e2e_node_modules_source" "$checkout/tests/e2e/" ||
			fail "cannot clone the verified E2E dependency tree into the isolated checkout"
	else
		cp -R -p "$e2e_node_modules_source" "$checkout/tests/e2e/" ||
			fail "cannot copy the verified E2E dependency tree into the isolated checkout"
	fi
	(
		cd "$checkout/tests/e2e"
		npm ls --depth=0
	) >"$evidence_dir/npm-ci.log" 2>&1 || {
		tail -n 40 "$evidence_dir/npm-ci.log" >&2
		fail "cloned Playwright dependency tree is incomplete"
	}
	printf 'dependencies=verified APFS clone of current checkout node_modules\nsource_lockfile_sha256=%s\n' \
		"$(shasum -a 256 "$root/tests/e2e/package-lock.json" | awk '{print $1}')" \
		>>"$evidence_dir/npm-ci.log"
else
	(
		cd "$checkout/tests/e2e"
		npm ci --no-audit --no-fund
	) >"$evidence_dir/npm-ci.log" 2>&1 || {
		tail -n 40 "$evidence_dir/npm-ci.log" >&2
		fail "Playwright harness installation failed"
	}
fi
if [ -n "${PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH:-}" ]; then
	[ -x "$PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH" ] || fail "configured Chromium executable is not executable"
	printf 'Using explicitly configured Chromium executable\n' >"$evidence_dir/playwright-install.log"
else
	export TMPDIR="$run_tmp_dir"
	(
		cd "$checkout/tests/e2e"
		npx playwright install chromium
	) >"$evidence_dir/playwright-install.log" 2>&1 || {
		tail -n 40 "$evidence_dir/playwright-install.log" >&2
		fail "isolated Playwright Chromium installation failed"
	}
fi
export TMPDIR="$run_tmp_dir"

build_identity=$(python3 - "$checkout" <<'PY'
import hashlib
import pathlib
import subprocess
import sys

checkout = pathlib.Path(sys.argv[1])
head = subprocess.run(
    ["git", "rev-parse", "HEAD"], cwd=checkout, capture_output=True, text=True, check=True
).stdout.strip()
files = [
    checkout / "bin/zubrium",
    checkout / "pkg/static/dist/index.html",
    checkout / "main/internal/composition/profile_full_generated.go",
    checkout / "tests/e2e/package-lock.json",
    checkout / "tests/qa/e2e-scenarios.json",
]
digest = hashlib.sha256()
digest.update(head.encode())
for path in files:
    if not path.is_file():
        raise SystemExit("missing build artifact: " + str(path.relative_to(checkout)))
    digest.update(str(path.relative_to(checkout)).encode())
    digest.update(path.read_bytes())
print("e2e-" + digest.hexdigest()[:40])
PY
) || fail "cannot compute build identity from the copied artifacts"
export ZUBRIUM_BUILD_IDENTITY="$build_identity"

mkdir -p "$run_dir/staging/feature-import" "$run_dir/staging/media" "$run_dir/staging/prerender" "$run_dir/staging/router" "$checkout/pkg/static/dist"
chmod 700 "$run_dir/staging" "$run_dir/staging/feature-import" "$run_dir/staging/media" "$run_dir/staging/prerender" "$run_dir/staging/router"

atlas_wrapper="$run_dir/atlas-wrapper.py"
python3 - "$atlas_wrapper" "$checkout/tests/qa/docker/atlas-wrapper.py" "$docker_context" "$docker_config_dir" <<'PY' || fail "cannot write run-scoped Atlas context shim"
import pathlib
import sys

target = pathlib.Path(sys.argv[1])
bridge = pathlib.Path(sys.argv[2])
context, docker_config = sys.argv[3:5]
script = f'''#!/usr/bin/env python3
import os
import runpy
import sys
os.environ["DOCKER_CONTEXT"] = {context!r}
os.environ["DOCKER_CONFIG"] = {docker_config!r}
runpy.run_path({str(bridge)!r}, run_name="__main__")
'''
target.write_text(script, encoding="utf-8")
target.chmod(0o700)
PY
chmod 700 "$atlas_wrapper"

write_config() {
	target=$1
	file_set_id=$2
	bindings_json=$3
	retirement_json=$4
	forms_credential_env=$5
	python3 - "$checkout" "$target" "$admin_port" "$public_port" "$atlas_wrapper" \
		"$run_dir/staging/feature-import" "$run_dir/staging/prerender" "$run_dir/staging/router" \
		"$file_set_id" "$bindings_json" "$sandbox_platform" "$evidence_dir/observability" \
		"$config_s3_endpoint" "$WEBSITE_TEST_S3_BUCKET" "$retirement_json" "$forms_credential_env" <<'PY'
import json
import os
import pathlib
import re
import sys

(
    checkout, target, admin_port, public_port, atlas,
    feature_stage, prerender_stage, router_stage, file_set_id, bindings_json,
    sandbox_platform, observability_dir, s3_endpoint, s3_bucket, retirement_json, forms_credential_env,
) = sys.argv[1:17]

source = (pathlib.Path(checkout) / "main/config.example.yaml").read_text(encoding="utf-8")
text = source


def replace_once(pattern, value, label):
    global text
    text, count = re.subn(pattern, lambda match: match.group(1) + value, text, count=1, flags=re.M)
    if count != 1:
        raise SystemExit("cannot patch " + label)


def yaml(value):
    return json.dumps(str(value))


replace_once(r"^(\s*listen_address:\s*).*$", "127.0.0.1:" + admin_port, "http.listen_address")
replace_once(r"^(\s*public_listen_address:\s*).*$", "127.0.0.1:" + public_port, "router.public_listen_address")
if "  - http://127.0.0.1:8080" not in text:
    raise SystemExit("cannot patch admin allowed_origins")
text = text.replace("  - http://127.0.0.1:8080", "  - http://127.0.0.1:" + admin_port, 1)
replace_once(r"^(\s*database_url_env:\s*).*$", "CORE_QA_RUNTIME_DATABASE_URL", "core database env")
replace_once(r"^(\s*migration_database_url_env:\s*).*$", "CORE_QA_MIGRATION_DATABASE_URL", "core migration env")
replace_once(r"^(\s*s3_endpoint:\s*).*$", yaml(s3_endpoint), "s3 endpoint")
replace_once(r"^(\s*s3_bucket:\s*).*$", yaml(s3_bucket), "s3 bucket")
replace_once(r"^(\s*s3_access_key_env:\s*).*$", "WEBSITE_TEST_S3_ACCESS_KEY", "s3 access env")
replace_once(r"^(\s*s3_secret_key_env:\s*).*$", "WEBSITE_TEST_S3_SECRET_KEY", "s3 secret env")
replace_once(r"^(\s*atlas_binary:\s*).*$", yaml(atlas), "atlas binary")
replace_once(r"^(\s*part_size_bytes:\s*).*$", "1048576", "Loader acceptance part size")
replace_once(r"^(\s*visitor_session_ttl:\s*).*$", "1m", "Forms acceptance session TTL")
replace_once(r"^(\s*visitor_session_cleanup_interval:\s*).*$", "2s", "Forms acceptance session cleanup")
replace_once(r"^([ \t]*default_page_size:[ \t]*)50$", "1", "Admin API single-row page size for CSV concurrency acceptance")
replace_once(r"^(\s*export_max_concurrent:\s*).*$", "1", "Forms acceptance CSV concurrency limit")
replace_once(r"^(\s*export_max_rows:\s*).*$", "30", "Forms acceptance CSV row limit")
replace_once(r"^(\s*export_max_bytes:\s*).*$", "16384", "Forms acceptance CSV byte limit")
otlp_endpoint = os.environ.get("WEBSITE_E2E_OTLP_ENDPOINT", "").strip()
if otlp_endpoint:
    from urllib.parse import urlsplit
    parsed = urlsplit(otlp_endpoint)
    if parsed.scheme != "http" or parsed.hostname not in {"127.0.0.1", "localhost"} or not parsed.port or parsed.path not in {"", "/"} or parsed.query or parsed.fragment or parsed.username or parsed.password:
        raise SystemExit("WEBSITE_E2E_OTLP_ENDPOINT must be a loopback HTTP endpoint without credentials or path")
    instance_id = os.environ.get("WEBSITE_E2E_RUN_ID", "website-e2e")
    observability_block = (
        "observability:\n"
        "  mode: otel\n"
        "  min_level: info\n"
        "  service_version: website-e2e\n"
        "  instance_id: " + yaml(instance_id) + "\n"
        "  otlp:\n"
        "    endpoint: " + yaml(otlp_endpoint) + "\n"
        "    insecure: true\n"
        "    timeout: 5s\n"
        "    headers_env: ZUBRIUM_E2E_OTLP_HEADERS"
    )
else:
    observability_block = (
        "observability:\n"
        "  mode: file\n"
        "  min_level: info\n"
        "  file:\n"
        "    directory: " + yaml(observability_dir) + "\n"
        "    max_file_bytes: 16777216\n"
        "    max_files: 4"
    )
text, count = re.subn(
    r"observability:\n  mode: noop\n  min_level: info",
    lambda _: observability_block,
    text,
    count=1,
)
if count != 1:
    raise SystemExit("cannot patch E2E file observability")
text = text.replace("ZUBRIUM_ROUTER_SERVICE_CREDENTIAL", "ZUBRIUM_E2E_SERVICE_CREDENTIAL")
text = text.replace("ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL", forms_credential_env)
text = text.replace("ZUBRIUM_CONTENT_SERVICE_CREDENTIAL", "ZUBRIUM_E2E_SERVICE_CREDENTIAL")
text = text.replace("ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL", "ZUBRIUM_E2E_SERVICE_CREDENTIAL")
text = text.replace("core:\n", "core:\n  bootstrap_secret_env: ZUBRIUM_E2E_SERVICE_CREDENTIAL\n", 1)
text = text.replace("  upload_staging_directory: /var/lib/zubrium/router-staging",
                    "  upload_staging_directory: " + yaml(router_stage), 1)

feature_block = "\n".join([
    "feature_import:",
    "  target_file_set_id: " + yaml(file_set_id),
    "  output_groups:",
    "    - features",
    "  staging_directory: " + yaml(feature_stage),
    "  service_credential_env: ZUBRIUM_E2E_SERVICE_CREDENTIAL",
    "  max_archive_bytes: 1048576",
    "  max_entries: 16",
    "  max_entry_bytes: 65536",
    "  max_expanded_bytes: 262144",
    "  max_compression_ratio: 100",
    "",
])
prerender_block = "\n".join([
    "prerender:",
    "  sandbox_image: " + yaml(os.environ["WEBSITE_QA_PRERENDER_IMAGE"]),
    "  sandbox_platform: " + yaml(sandbox_platform),
    "  staging_directory: " + yaml(prerender_stage),
    '  cpus: "1"',
    "  memory_limit_bytes: 536870912",
    "  pids_limit: 128",
    "  max_document_bytes: 1048576",
    "  max_plan_bytes: 1048576",
    "  max_artifacts: 32",
    "  max_artifact_bytes: 2097152",
    "  max_total_bytes: 8388608",
    "  timeout: 90s",
    "",
])
media_block = "\n".join([
    "media:",
    "  service_credential_env: ZUBRIUM_E2E_SERVICE_CREDENTIAL",
    "  sandbox_image: " + yaml(os.environ["WEBSITE_QA_MEDIA_IMAGE"]),
    "  staging_directory: " + yaml(str(pathlib.Path(prerender_stage).parent / "media")),
    "  processor_version: ffmpeg-7.1-web019",
    '  cpus: "1"',
    "  memory_limit_bytes: 536870912",
    "  pids_limit: 128",
    "  max_input_bytes: 4194304",
    "  max_output_bytes: 8388608",
    "  max_pixels: 16777216",
    "  max_streams: 4",
    "  max_frames: 216000",
    "  max_concurrency: 2",
    "  timeout: 90s",
    "",
])
sandbox_executor_block = "\n".join([
    "sandbox_executor:",
    "  docker_binary: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_BINARY"]),
    "  docker_host: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_HOST"]),
    "  ca_cert_file: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE"]),
    "  client_cert_file: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE"]),
    "  client_key_file: " + yaml(os.environ["WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE"]),
    "",
])
bindings = json.loads(bindings_json)
publication_block = ""
if bindings:
    lines = ["publication:", "  bindings:"]
    for binding in bindings:
        lines.extend([
            "    - route_id: " + yaml(binding["route_id"]),
            "      page_snapshot_id: " + yaml(binding["page_snapshot_id"]),
            "      locale: " + yaml(binding["locale"]),
        ])
    lines.extend([
        "  website_credential_env: ZUBRIUM_E2E_SERVICE_CREDENTIAL",
        "  build_timeout: 10m",
        "  poll_interval: 1s",
        "",
    ])
    publication_block = "\n".join(lines)

retirement_bindings = json.loads(retirement_json)
retirement_block = ""
if retirement_bindings:
    lines = ["retirement:", "  website_credential_env: ZUBRIUM_E2E_SERVICE_CREDENTIAL", "  bindings:"]
    for binding in retirement_bindings:
        lines.append("    - page_id: " + yaml(binding["page_id"]))
        lines.append("      route_ids:")
        for route_id in binding["route_ids"]:
            lines.append("        - " + yaml(route_id))
    lines.append("")
    retirement_block = "\n".join(lines)

if "\nhttp:\n" not in text:
    raise SystemExit("cannot locate http block")
text = text.replace("\nhttp:\n", "\n" + feature_block + sandbox_executor_block + media_block + prerender_block + publication_block + retirement_block + "http:\n", 1)
pathlib.Path(target).write_text(text, encoding="utf-8")
PY
}

wait_ready() {
	python3 - "$admin_port" <<'PY'
import http.client
import sys
import time

port = int(sys.argv[1])
deadline = time.monotonic() + 180
while time.monotonic() < deadline:
    connection = None
    try:
        connection = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
        connection.request("GET", "/readyz", headers={"Cache-Control": "no-store"})
        response = connection.getresponse()
        response.read()
        if response.status == 204:
            raise SystemExit(0)
    except Exception:
        pass
    finally:
        if connection is not None:
            connection.close()
    time.sleep(1)
raise SystemExit(1)
PY
}

wait_port_free() {
	python3 - "$1" <<'PY'
import subprocess
import sys
import time

port = int(sys.argv[1])
deadline = time.monotonic() + 60
while time.monotonic() < deadline:
    result = subprocess.run(["lsof", "-nP", "-t", "-iTCP:%d" % port, "-sTCP:LISTEN"],
                            capture_output=True, text=True)
    if result.returncode == 1 and not result.stdout.strip():
        raise SystemExit(0)
    time.sleep(0.5)
raise SystemExit(1)
PY
}

start_server() {
	config=$1
	phase=$2
	(
		cd "$checkout"
		exec "$checkout/bin/zubrium" --suppress-bootstrap-secret --config "$config"
	) >"$evidence_dir/server-$phase.log" 2>&1 &
	server_pid=$!
	wait_ready || {
		tail -n 40 "$evidence_dir/server-$phase.log" >&2
		if grep -q 'invalid engine data operation' "$evidence_dir/server-$phase.log"; then
			printf 'run-website-router-e2e: product composition did not register the worker/publication module descriptor; this is not an E2E scenario failure\n' >&2
		fi
		fail "server did not become ready in phase $phase"
	}
}

stop_server() {
	[ -n "$server_pid" ] || return 0
	kill "$server_pid" >/dev/null 2>&1 || true
	for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
		kill -0 "$server_pid" >/dev/null 2>&1 || break
		sleep 1
	done
	kill -9 "$server_pid" >/dev/null 2>&1 || true
	wait "$server_pid" 2>/dev/null || true
	server_pid=''
}

placeholder_file_set="00000000-0000-4000-8000-000000000001"
forms_service_credential_env=ZUBRIUM_E2E_SERVICE_CREDENTIAL
write_config "$run_dir/config-bootstrap.yaml" "$placeholder_file_set" '[]' '[]' "$forms_service_credential_env" || fail "cannot write bootstrap config"
cp "$run_dir/config-bootstrap.yaml" "$evidence_dir/config-bootstrap.yaml"

printf '==> starting phase 1 server (locales and FileSet bootstrap)\n'
start_server "$run_dir/config-bootstrap.yaml" bootstrap
(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	E2E_RUN_ID="$run_id" \
	E2E_STATE_FILE="$state_file" \
		node setup.mjs prepare
) >"$evidence_dir/setup-prepare.log" 2>&1 || {
	tail -n 40 "$evidence_dir/setup-prepare.log" >&2
	fail "E2E bootstrap fixtures failed"
}

forms_service_env_file="$run_dir/forms-service.env"
python3 - "$state_file" "$forms_service_env_file" <<'PY' || fail "cannot prepare isolated Forms service identity"
import json
import os
import pathlib
import shlex
import sys

state = json.loads(pathlib.Path(sys.argv[1]).read_text(encoding="utf-8"))
credential = state.get("formsServiceCredential")
principal_id = state.get("formsServicePrincipalID")
if not isinstance(credential, str) or not credential or not isinstance(principal_id, str) or not principal_id:
    raise SystemExit("Forms service principal is missing from private run state")
target = pathlib.Path(sys.argv[2])
with target.open("x", encoding="utf-8") as output:
    output.write("export ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL=" + shlex.quote(credential) + "\n")
    output.write("export ZUBRIUM_E2E_FORMS_SERVICE_PRINCIPAL_ID=" + shlex.quote(principal_id) + "\n")
os.chmod(target, 0o600)
PY
. "$forms_service_env_file"
forms_service_credential_env=ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL

file_set_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["fileSetID"])' "$state_file")
write_config "$run_dir/config-fixtures.yaml" "$file_set_id" '[]' '[]' "$forms_service_credential_env" || fail "cannot write fixtures config"
cp "$run_dir/config-fixtures.yaml" "$evidence_dir/config-fixtures.yaml"
stop_server
wait_port_free "$admin_port" || fail "admin port was not released before restart"
wait_port_free "$public_port" || fail "public port was not released before restart"

printf '==> starting phase 2 server (feature, snapshot, builds, routes)\n'
start_server "$run_dir/config-fixtures.yaml" fixtures
(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	E2E_RUN_ID="$run_id" \
	E2E_STATE_FILE="$state_file" \
		node setup.mjs fixtures
) >"$evidence_dir/setup-fixtures.log" 2>&1 || {
	tail -n 60 "$evidence_dir/setup-fixtures.log" >&2
	fail "E2E content fixtures failed"
}

bindings=$(python3 - "$state_file" <<'PY'
import json
import sys

state = json.load(open(sys.argv[1], encoding="utf-8"))
print(json.dumps([
    {"route_id": route["id"], "page_snapshot_id": state["snapshotID"], "locale": locale}
    for route in state["routes"] for locale in state["locales"]
]))
PY
) || fail "cannot build publication bindings"
retirement_bindings=$(python3 - "$state_file" <<'PY'
import json
import sys

state = json.load(open(sys.argv[1], encoding="utf-8"))
print(json.dumps([{"page_id": state["pageID"], "route_ids": [route["id"] for route in state["routes"]]}]))
PY
) || fail "cannot build retirement bindings"
final_config="$checkout/main/qa-e2e.yaml"
write_config "$final_config" "$file_set_id" "$bindings" "$retirement_bindings" "$forms_service_credential_env" || fail "cannot write final config"
cp "$final_config" "$evidence_dir/config-final.yaml"
stop_server
wait_port_free "$admin_port" || fail "admin port was not released before final restart"
wait_port_free "$public_port" || fail "public port was not released before final restart"

printf '==> starting final server with trusted publication bindings\n'
start_server "$final_config" final
unset ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL

printf '==> restarting before the short-lived Forms session expires\n'
# The E2E profile sets a one-minute visitor TTL for expiry acceptance. The
# session and multipart upload were created during fixture setup, so verify
# their restart behavior before the longer WEB-038 recovery workflow runs.
stop_server
wait_port_free "$admin_port" || fail "admin port was not released before Loader restart"
wait_port_free "$public_port" || fail "public port was not released before Loader restart"
. "$forms_service_env_file"
start_server "$final_config" loader-restart
unset ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL

printf '==> resuming multipart Loader upload after process restart\n'
(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	E2E_RUN_ID="$run_id" \
	E2E_STATE_FILE="$state_file" \
	E2E_DISPOSABLE=1 \
		GOWORK=off go test -v -count=1 -run '^TestLoaderRestart$/^LOADER-005$' .
) >"$evidence_dir/loader-resume.log" 2>&1 || {
	tail -n 40 "$evidence_dir/loader-resume.log" >&2
	fail "Loader multipart restart scenario failed"
}
grep -qF -- '--- PASS: TestLoaderRestart/LOADER-005' "$evidence_dir/loader-resume.log" || fail "missing exact PASS for LOADER-005"

printf '==> settling baseline publications before Playwright tests\n'
(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	E2E_RUN_ID="$run_id" \
	E2E_STATE_FILE="$state_file" \
		node setup.mjs baseline
) >"$evidence_dir/setup-baseline.log" 2>&1 || {
	tail -n 60 "$evidence_dir/setup-baseline.log" >&2
	fail "E2E baseline settlement failed"
}

printf '==> exercising WEB-038 production process recovery\n'
WEBSITE_QA_DOCKER_BINARY="$docker_bin" \
WEBSITE_QA_POSTGRES_CONTAINER="website-qa-$resource_run_id-postgres-1" \
WEBSITE_QA_POSTGRES_PASSWORD="$CORE_QA_POSTGRES_PASSWORD" \
WEBSITE_QA_ADMIN_PORT="$admin_port" \
WEBSITE_QA_PUBLIC_PORT="$public_port" \
WEBSITE_QA_PRODUCT_PID="$server_pid" \
WEBSITE_QA_PRODUCT_BINARY="$checkout/bin/zubrium" \
WEBSITE_QA_PRODUCT_CONFIG="$final_config" \
WEBSITE_QA_PRODUCT_CWD="$checkout" \
WEBSITE_QA_FORMS_SERVICE_ENV_FILE="$forms_service_env_file" \
WEBSITE_QA_EVIDENCE_DIR="$evidence_dir" \
WEBSITE_QA_CHECKOUT="$checkout" \
WEBSITE_QA_RUN_ID="$run_id" \
WEBSITE_QA_STATE_FILE="$state_file" \
WEBSITE_QA_SERVICE_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	bash "$root/tests/qa/run-website-build-recovery-e2e.sh" \
	>"$evidence_dir/website-build-recovery-runner.log" 2>&1 || {
	tail -n 100 "$evidence_dir/website-build-recovery-runner.log" >&2
	fail "WEB-038 full-profile restart acceptance failed"
}
server_pid=$(cat "$evidence_dir/website-build-recovery-server.pid")

printf '==> verifying target build identity and listener ownership\n'
QA_BROWSER_CONFIG="$final_config" \
EXPECTED_BUILD_IDENTITY="$build_identity" \
	"$root/tests/qa/browser/verify-target.sh" "$checkout" "$admin_port" "$public_port" \
	>"$evidence_dir/verify-target.log" 2>&1 || {
		cat "$evidence_dir/verify-target.log" >&2
		fail "target verification failed"
	}

if [ -n "$cache_proxy_port" ]; then
	printf '==> running CACHE-009 through disposable nginx\n'
	nginx_dir="$run_dir/nginx"
	mkdir -p "$nginx_dir/cache" "$nginx_dir/client" "$nginx_dir/proxy"
	nginx -v >"$evidence_dir/cache-proxy-version.log" 2>&1
	cat >"$nginx_dir/nginx.conf" <<EOF
daemon off;
pid "$nginx_dir/nginx.pid";
error_log stderr notice;
events { worker_connections 64; }
http {
    access_log off;
    client_body_temp_path "$nginx_dir/client";
    proxy_temp_path "$nginx_dir/proxy";
    proxy_cache_path "$nginx_dir/cache" keys_zone=qa:1m max_size=32m inactive=10m;
    proxy_cache qa;
    proxy_cache_valid any 1m;
    proxy_http_version 1.1;
    proxy_cache_bypass \$cookie_zubrium_locale;
    proxy_no_cache \$cookie_zubrium_locale;
    add_header X-QA-Cache-Status \$upstream_cache_status always;
    server {
        listen 127.0.0.1:$cache_proxy_port;
        location /api/admin/ { proxy_pass http://127.0.0.1:$admin_port; }
        location / { proxy_pass http://127.0.0.1:$public_port; }
    }
}
EOF
	nginx -p "$nginx_dir" -c "$nginx_dir/nginx.conf" >"$evidence_dir/cache-proxy.log" 2>&1 &
	cache_proxy_pid=$!
	python3 - "$cache_proxy_port" <<'PY' || fail "caching proxy did not become ready"
import socket
import sys
import time

for _ in range(50):
    try:
        with socket.create_connection(("127.0.0.1", int(sys.argv[1])), timeout=1):
            raise SystemExit(0)
    except OSError:
        time.sleep(0.1)
raise SystemExit(1)
PY
	python3 "$checkout/tests/go-overlay.py" >"$run_dir/cache-proxy-overlay.json"
	CACHE_ROUTER_TEST_DISPOSABLE=1 \
	CACHE_ROUTER_TEST_PROXY_BASE_URL="http://127.0.0.1:$cache_proxy_port" \
	CACHE_ROUTER_TEST_ADMIN_ORIGIN="http://127.0.0.1:$admin_port" \
	CACHE_ROUTER_TEST_ADMIN_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	CACHE_ROUTER_TEST_PAGE_PATH="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["routes"][0]["path"])' "$state_file")" \
	CACHE_ROUTER_TEST_FORM_PATH="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["formSessionPath"])' "$state_file")" \
	CACHE_ROUTER_TEST_TIMEOUT=20s \
		go -C "$checkout/presentation/router" test -count=1 -overlay="$run_dir/cache-proxy-overlay.json" \
			-run '^TestCacheRouterScenario$/^CACHE-009$' -v . >"$evidence_dir/cache-proxy-acceptance.log" 2>&1 || {
		cat "$evidence_dir/cache-proxy-acceptance.log" >&2
		fail "CACHE-009 failed through disposable nginx"
	}
	grep -qF -- '--- PASS: TestCacheRouterScenario/CACHE-009' "$evidence_dir/cache-proxy-acceptance.log" ||
		fail "missing exact PASS for CACHE-009"
fi

printf '==> running Playwright scenarios through Go ledger shim\n'
playwright_go_test_args=(-v -count=1 -skip '^(TestLoaderRestart|TestFormsRestartRecovery)$')
if [ -n "${WEBSITE_E2E_GO_TEST_RUN:-}" ]; then
	[ -n "${WEBSITE_E2E_EXPECTED_SCENARIOS:-}" ] || fail "filtered E2E runs must set WEBSITE_E2E_EXPECTED_SCENARIOS"
	playwright_go_test_args+=(-run "$WEBSITE_E2E_GO_TEST_RUN")
	expected_scenarios=$WEBSITE_E2E_EXPECTED_SCENARIOS
else
expected_scenarios='E2E-PUB-001 WEB-030 CONTENT-005 CONTENT-006 E2E-MEDIA-001 E2E-RET-001 E2E-LOC-001 E2E-DESIGN-001 E2E-DESIGN-002 DESIGN-008 E2E-ROUTER-006 E2E-ROUTER-PATH-003 E2E-ROUTER-PATH-004 E2E-ROUTER-PATH-005 E2E-ROUTER-PATH-006 E2E-FORMS-001 FORMS-005 FORMS-LIVE-007 FORMS-LIVE-008 FORMS-LIVE-009 UI-POL-001 UI-POL-002 UI-POL-003 UI-POL-004 UI-POL-005 UI-POL-006 UI-POL-007 UI-POL-008 UI-POL-010 UI-POL-011 UI-POL-012 UI-POL-013'
fi
set +e
(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_EXPECTED_BUILD_IDENTITY="$build_identity" \
	E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
	E2E_FORMS_SERVICE_PRINCIPAL_ID="$ZUBRIUM_E2E_FORMS_SERVICE_PRINCIPAL_ID" \
	E2E_RUN_ID="$run_id" \
	E2E_LIGHTHOUSE_OUTPUT_FILE="$evidence_dir/lighthouse-ui-pol-004.json" \
	E2E_STATE_FILE="$state_file" \
	E2E_DISPOSABLE=1 \
		GOWORK=off go test "${playwright_go_test_args[@]}" ./...
) >"$evidence_dir/playwright.log" 2>&1
test_status=$?
set -e

if [ "$test_status" -ne 0 ] && [ -d "$checkout/tests/e2e/test-results" ]; then
	mkdir -p "$evidence_dir/test-results"
	cp -R "$checkout/tests/e2e/test-results/." "$evidence_dir/test-results/"
fi

for scenario in $expected_scenarios; do
	# Go's t.Logf indents the Playwright reporter's output; require the exact
	# PASS line apart from that harness indentation.
	if ! grep -Eq "^[[:space:]]*PASS $scenario[[:space:]]*$" "$evidence_dir/playwright.log"; then
		printf 'run-website-router-e2e: missing exact PASS line for %s\n' "$scenario" >&2
		printf '==> relevant E2E output\n' >&2
		grep -E '^(PASS|FAIL|--- (PASS|FAIL)|[[:space:]]+--- (PASS|FAIL))' "$evidence_dir/playwright.log" >&2 || true
		fail "live E2E assertion failed ($scenario)"
	fi
done
[ "$test_status" -eq 0 ] || fail "Go/Playwright runner exited with status $test_status"

if [ -z "${WEBSITE_E2E_GO_TEST_RUN:-}" ]; then
	printf '==> testing Forms attachment and pending submission recovery after restart\n'
	forms_recovery_config="$run_dir/config-forms-recovery.yaml"
	python3 - "$final_config" "$forms_recovery_config" <<'PY' || fail "cannot prepare controlled Forms recovery profile"
import pathlib
import re
import sys

source, target = map(pathlib.Path, sys.argv[1:])
text = source.read_text(encoding="utf-8")
text, count = re.subn(r"(?m)^(  visitor_session_cleanup_interval: )2s$", r"\g<1>24h", text, count=1)
if count != 1:
    raise SystemExit("expected exactly one configured 2s Forms cleanup interval")
target.write_text(text, encoding="utf-8")
target.chmod(0o600)
PY
	cp "$forms_recovery_config" "$evidence_dir/config-forms-recovery.yaml"
	stop_server
	wait_port_free "$admin_port" || fail "admin port was not released before Forms recovery profile"
	wait_port_free "$public_port" || fail "public port was not released before Forms recovery profile"
	. "$forms_service_env_file"
	start_server "$forms_recovery_config" forms-recovery-before
	unset ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
		E2E_RUN_ID="$run_id" \
		E2E_STATE_FILE="$state_file" \
		E2E_DISPOSABLE=1 \
			node setup.mjs forms-pending-prepare
	) >"$evidence_dir/forms-live-010-fixture.log" 2>&1 || {
		cat "$evidence_dir/forms-live-010-fixture.log" >&2
		fail "cannot prepare Forms restart attachment fixture"
	}
	forms_schema_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["formsRecovery"]["schemaID"])' "$state_file")
	forms_session_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["formsRecovery"]["sessionID"])' "$state_file")
	forms_file_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["formsRecovery"]["fileID"])' "$state_file")
	forms_submission_id=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["formsRecovery"]["expectedSubmissionID"])' "$state_file")
	for forms_uuid in "$forms_schema_id" "$forms_session_id" "$forms_file_id" "$forms_submission_id"; do
		[[ "$forms_uuid" =~ ^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$ ]] || fail "Forms recovery fixture returned a non-UUID identifier"
	done
	forms_trigger_suffix=$(printf '%s' "$resource_run_id" | tr '-' '_')
	forms_trigger="qa_forms_failure_$forms_trigger_suffix"
	forms_failure_function="qa_fail_forms_submission_$forms_trigger_suffix"
	"$docker_bin" exec -i -e PGPASSWORD "website-qa-$run_id-postgres-1" \
		psql -X -q -v ON_ERROR_STOP=1 -U core_qa_admin -d zubrium_core_qa_platform <<SQL \
		>"$evidence_dir/forms-live-010-failure-injection.log" 2>&1 || fail "cannot install scoped Forms failure injection"
SELECT 'preexisting_submission_rows=' || count(*) FROM data.records
  WHERE namespace = 'forms/submissions' AND record_key = '$forms_submission_id';
CREATE FUNCTION public.$forms_failure_function() RETURNS trigger LANGUAGE plpgsql AS \$\$
BEGIN
  IF NEW.namespace = 'forms/submissions' AND NEW.record_key = '$forms_submission_id' THEN
    RAISE EXCEPTION 'disposable Forms recovery acceptance injected one submission-store failure';
  END IF;
  RETURN NEW;
END;
\$\$;
CREATE TRIGGER $forms_trigger BEFORE INSERT ON data.records
  FOR EACH ROW EXECUTE FUNCTION public.$forms_failure_function();
SELECT 'installed_trigger_rows=' || count(*) FROM pg_trigger
  WHERE tgname = '$forms_trigger' AND NOT tgisinternal;
SQL
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
		E2E_RUN_ID="$run_id" \
		E2E_STATE_FILE="$state_file" \
		E2E_DISPOSABLE=1 \
			node setup.mjs forms-submit-interrupted
	) >"$evidence_dir/forms-live-010-interruption.log" 2>&1 || {
		cat "$evidence_dir/forms-live-010-interruption.log" >&2
		fail "Forms submission was not interrupted at the expected durable boundary"
	}
	python3 - "$docker_bin" "website-qa-$run_id-postgres-1" "$forms_session_id" "$forms_submission_id" "$forms_file_id" \
		>"$evidence_dir/forms-live-010-reservation.json" <<'PY' || fail "Forms reservation was not durable before restart"
import json
import os
import subprocess
import sys

docker, container, session_id, submission_id, file_id = sys.argv[1:]
# Core persists the module descriptor owner ID, not main's `engine.forms` component ID.
query = (
    "SELECT json_build_object('state',payload->>'state','submission_id',payload->>'submission_id',"
    "'attachments',payload->'submission_attachments','used_upload_ids',payload->'used_upload_ids',"
    "'submission_record_count',(SELECT count(*)::int FROM data.records "
    f"WHERE engine_id='forms' AND namespace='forms/submissions' AND record_key='{submission_id}'))::text "
    "FROM data.records WHERE engine_id='forms' AND namespace='forms/sessions' "
    f"AND payload->>'id'='{session_id}'"
)
env = {**os.environ, "PGPASSWORD": os.environ["CORE_QA_POSTGRES_PASSWORD"]}
result = subprocess.run(
    [docker, "exec", "-e", "PGPASSWORD", container, "psql", "-X", "-qAt", "-U", "core_qa_admin",
     "-d", "zubrium_core_qa_platform", "-c", query],
    env=env, capture_output=True, text=True, check=False,
)
if result.returncode:
    raise SystemExit(result.stderr.strip() or "cannot read the Forms recovery reservation")
lines = [line for line in result.stdout.splitlines() if line.strip()]
if len(lines) != 1:
    raise SystemExit(f"expected one durable Forms session row, got {len(lines)}")
record = json.loads(lines[0])
if record.get("state") != "submitting" or record.get("submission_id") != submission_id:
    raise SystemExit(f"session did not retain the expected pending reservation: {record}")
if record.get("attachments") != [file_id] or len(record.get("used_upload_ids") or []) != 1:
    raise SystemExit(f"pending reservation did not pin its committed attachment: {record}")
if record.get("submission_record_count") != 0:
    raise SystemExit(f"failure injection left a partial accepted submission: {record}")
json.dump(record, sys.stdout, indent=2, sort_keys=True)
sys.stdout.write("\n")
PY
	stop_server
	wait_port_free "$admin_port" || fail "admin port was not released before Forms recovery restart"
	wait_port_free "$public_port" || fail "public port was not released before Forms recovery restart"
	"$docker_bin" exec -i -e PGPASSWORD "website-qa-$run_id-postgres-1" \
		psql -X -q -v ON_ERROR_STOP=1 -U core_qa_admin -d zubrium_core_qa_platform <<SQL \
		>"$evidence_dir/forms-live-010-failure-removal.log" 2>&1 || fail "cannot remove scoped Forms failure injection"
DROP TRIGGER $forms_trigger ON data.records;
DROP FUNCTION public.$forms_failure_function();
SQL
	. "$forms_service_env_file"
	start_server "$forms_recovery_config" forms-recovery-after
	unset ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
		E2E_RUN_ID="$run_id" \
		E2E_STATE_FILE="$state_file" \
		E2E_DISPOSABLE=1 \
			GOWORK=off go test -v -count=1 -run '^TestFormsRestartRecovery$/^FORMS-LIVE-010$' .
	) >"$evidence_dir/forms-live-010.log" 2>&1 || {
		cat "$evidence_dir/forms-live-010.log" >&2
		fail "Forms recovery after restart failed"
	}
	grep -qF -- '--- PASS: TestFormsRestartRecovery/FORMS-LIVE-010' "$evidence_dir/forms-live-010.log" ||
		fail "missing exact PASS for FORMS-LIVE-010"
	stop_server
	wait_port_free "$admin_port" || fail "admin port was not released before accepted Forms restart"
	wait_port_free "$public_port" || fail "public port was not released before accepted Forms restart"
	. "$forms_service_env_file"
	start_server "$forms_recovery_config" forms-accepted-restart
	unset ZUBRIUM_E2E_FORMS_SERVICE_CREDENTIAL
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$ZUBRIUM_E2E_SERVICE_CREDENTIAL" \
		E2E_RUN_ID="$run_id" E2E_STATE_FILE="$state_file" E2E_DISPOSABLE=1 \
			node setup.mjs forms-accepted-assert
	) >"$evidence_dir/forms-accepted-restart.log" 2>&1 || {
		cat "$evidence_dir/forms-accepted-restart.log" >&2
		fail "accepted Forms submission did not survive restart"
	}
	grep -qF -- 'PASS FORMS-ACCEPTED-RESTART' "$evidence_dir/forms-accepted-restart.log" ||
		fail "missing accepted Forms restart evidence"
fi

printf '==> E2E suite passed (run %s)\n' "$run_id"
