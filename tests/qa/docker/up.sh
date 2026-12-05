#!/usr/bin/env sh
# Start a run-scoped disposable PostgreSQL + MinIO stack for integration QA.
# Credentials are generated into a 0600 file under TMPDIR and are never printed.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_file="$script_dir/compose.yaml"
bucket_helper="$script_dir/ensure-bucket.py"
tmp_root=${TMPDIR:-/tmp}
wait_timeout=${WEBSITE_QA_WAIT_TIMEOUT:-120}
media_image=${WEBSITE_TEST_MEDIA_IMAGE:-}
docker_context=${DOCKER_CONTEXT:-}
case "$docker_context" in
	''|*[!a-zA-Z0-9._-]*) printf '%s\n' "up: set DOCKER_CONTEXT to the verified disposable Docker context" >&2; exit 1 ;;
esac
[ "$docker_context" != default ] || { printf '%s\n' "up: default Docker context is forbidden for destructive QA" >&2; exit 1; }
export DOCKER_CONTEXT="$docker_context"

docker_cmd() {
	docker --context "$docker_context" "$@"
}

usage() {
	printf '%s\n' "usage: $0" >&2
}

fail() {
	printf '%s\n' "up: $*" >&2
	exit 1
}

[ "$#" -eq 0 ] || { usage; exit 64; }
command -v docker >/dev/null 2>&1 || fail "docker is not available"
command -v python3 >/dev/null 2>&1 || fail "python3 is not available"
[ -f "$compose_file" ] || fail "compose file not found: $compose_file"
[ -f "$bucket_helper" ] || fail "bucket helper not found: $bucket_helper"
[ -f "$script_dir/context_wrapper.py" ] || fail "Docker context wrapper helper is missing"
[ -x "$script_dir/atlas-wrapper.py" ] || fail "pinned Atlas wrapper is missing or not executable"
[ -d "$tmp_root" ] || fail "TMPDIR does not exist: $tmp_root"
case "$wait_timeout" in
	''|*[!0-9]*) fail "WEBSITE_QA_WAIT_TIMEOUT must be a positive integer" ;;
esac
[ "$wait_timeout" -gt 0 ] || fail "WEBSITE_QA_WAIT_TIMEOUT must be a positive integer"

random_hex() {
	python3 -c 'import secrets, sys; print(secrets.token_hex(int(sys.argv[1])))' "$1"
}

normalize_run_id() {
	printf '%s' "$1" |
		tr '[:upper:]' '[:lower:]' |
		tr -c 'a-z0-9_-' '-' |
		sed 's/^-*//; s/-*$//'
}

read_env_value() {
	sed -n "s/^$1=//p" "$2" | sed -n '1p'
}

require_env_keys() {
	file=$1
	shift
	for key in "$@"; do
		[ -n "$(read_env_value "$key" "$file")" ] || fail "private env file is missing $key"
	done
}

all_env_keys="WEBSITE_TEST_RUN_ID COMPOSE_PROJECT_NAME WEBSITE_TEST_DISPOSABLE \
QA_PG_PORT QA_S3_API_PORT QA_S3_CONSOLE_PORT \
CORE_QA_POSTGRES_PASSWORD CORE_QA_RUNTIME_PASSWORD CORE_QA_MIGRATION_PASSWORD CORE_QA_ELEVATED_PASSWORD \
CORE_QA_OWNER_RESULT_DATABASE TEST_CORE_OWNER_TASK_RESULT_DATABASE_URL \
CORE_QA_S3_MOCK \
QA_S3_ACCESS_KEY QA_S3_SECRET_KEY WEBSITE_TEST_S3_ACCESS_KEY WEBSITE_TEST_S3_SECRET_KEY \
WEBSITE_TEST_S3_ENDPOINT WEBSITE_TEST_S3_BUCKET WEBSITE_TEST_S3_REGION \
WEBSITE_TEST_POSTGRES_DSN WEBSITE_TEST_POSTGRES_MIGRATION_DSN \
TEST_ATLAS_BINARY \
WEBSITE_TEST_DOCKER_BINARY WEBSITE_TEST_SANDBOX_DOCKER_BINARY WEBSITE_TEST_SANDBOX_DOCKER_HOST \
WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE \
WEBSITE_TEST_MEDIA_IMAGE \
DOCKER_CONTEXT DOCKER_CONFIG WEBSITE_QA_DOCKER_CONTEXT \
CORE_QA_POSTGRES_DSN CORE_QA_RUNTIME_DATABASE_URL CORE_QA_MIGRATION_DATABASE_URL \
TEST_CORE_PLATFORM_DATABASE_URL TEST_CORE_PLATFORM_MIGRATION_DATABASE_URL TEST_CORE_PLATFORM_ADMIN_DATABASE_URL \
TEST_CORE_PLATFORM_S3_ENDPOINT TEST_CORE_PLATFORM_S3_BUCKET TEST_CORE_PLATFORM_S3_ACCESS_KEY TEST_CORE_PLATFORM_S3_SECRET_KEY \
TEST_CORE_S3_ENDPOINT TEST_CORE_S3_BUCKET TEST_CORE_S3_ACCESS_KEY TEST_CORE_S3_SECRET_KEY"
all_env_keys="$all_env_keys TEST_CORE_DATABASE_URL TEST_CORE_BOOTSTRAP_DATABASE_URL \
TEST_CORE_MANAGER_RACE_DATABASE_URL TEST_CORE_CREDENTIAL_RACE_DATABASE_URL \
TEST_CORE_GROUPS_DATABASE_URL TEST_CORE_SCHEMA_DATABASE_URL TEST_CORE_DIRTY_DATABASE_URL \
TEST_CORE_ENGINE_DATA_DATABASE_URL TEST_CORE_RUNTIME_ROLE_DATABASE_URL \
TEST_CORE_RUNTIME_ROLE_MIGRATION_DATABASE_URL TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL \
TEST_COORDINATOR_DATABASE_URL TEST_COORDINATOR_WORKFLOW_DATABASE_URL \
TEST_COORDINATOR_WORKFLOW_RACE_DATABASE_URL TEST_COORDINATOR_CLASS_CLAIM_DATABASE_URL \
TEST_COORDINATOR_CHILDREN_DATABASE_URL TEST_COORDINATOR_CANCEL_DATABASE_URL \
TEST_COORDINATOR_STALE_CAPABILITY_DATABASE_URL TEST_COORDINATOR_RETRY_DATABASE_URL \
TEST_COORDINATOR_JOIN_DATABASE_URL TEST_COORDINATOR_DELAYED_DATABASE_URL \
TEST_COORDINATOR_RESTART_DATABASE_URL TEST_COORDINATOR_RESTART_PENDING_DATABASE_URL \
TEST_COORDINATOR_TAKEOVER_DATABASE_URL TEST_COORDINATOR_RETENTION_DATABASE_URL \
TEST_COORDINATOR_DEPENDENCY_DATABASE_URL TEST_COORDINATOR_DEPENDENCY_WAIT_DATABASE_URL \
TEST_COORDINATOR_EXHAUSTED_DATABASE_URL TEST_COORDINATOR_ISOLATED_POOLS_DATABASE_URL \
TEST_COORDINATOR_LIFECYCLE_DATABASE_URL"

raw_run_id=${WEBSITE_TEST_RUN_ID:-}
if [ -z "$raw_run_id" ]; then
	raw_run_id="qa-$(date -u +%Y%m%dT%H%M%SZ)-$(random_hex 4)"
fi
run_id=$(normalize_run_id "$raw_run_id")
[ -n "$run_id" ] || fail "WEBSITE_TEST_RUN_ID has no usable characters"
project_name="website-qa-$run_id"
env_file="$tmp_root/website-qa-${run_id}.env"
docker_config_dir="$tmp_root/website-qa-docker-config-$run_id"
atlas_wrapper="$tmp_root/website-qa-atlas-wrapper-$run_id.py"
docker_wrapper="$docker_config_dir/context-wrapper"
[ ! -L "$env_file" ] || fail "refusing a symlinked private env file: $env_file"

if [ -e "$env_file" ]; then
	[ -f "$env_file" ] || fail "private env file is not a regular file: $env_file"
	chmod 600 "$env_file" || fail "cannot restrict permissions on the private env file"
	recorded_run_id=$(read_env_value WEBSITE_TEST_RUN_ID "$env_file")
	[ "$recorded_run_id" = "$run_id" ] || fail "existing private env file belongs to another run"
	require_env_keys "$env_file" $all_env_keys
		recorded_context=$(read_env_value WEBSITE_QA_DOCKER_CONTEXT "$env_file")
	[ "$recorded_context" = "$docker_context" ] || fail "DOCKER_CONTEXT does not match the existing disposable run"
		recorded_docker_config=$(read_env_value DOCKER_CONFIG "$env_file")
		[ "$recorded_docker_config" = "\"$docker_config_dir\"" ] || fail "DOCKER_CONFIG does not match the run-scoped Docker config"
		recorded_atlas_wrapper=$(read_env_value TEST_ATLAS_BINARY "$env_file")
		[ "$recorded_atlas_wrapper" = "\"$atlas_wrapper\"" ] || fail "TEST_ATLAS_BINARY does not match the run-scoped Atlas wrapper"
		recorded_docker_wrapper=$(read_env_value WEBSITE_TEST_DOCKER_BINARY "$env_file")
		[ "$recorded_docker_wrapper" = "\"$docker_wrapper\"" ] || fail "WEBSITE_TEST_DOCKER_BINARY does not match the run-scoped Docker wrapper"
		recorded_media_image=$(read_env_value WEBSITE_TEST_MEDIA_IMAGE "$env_file")
		[ -n "$recorded_media_image" ] || fail "private env file is missing WEBSITE_TEST_MEDIA_IMAGE"
		if [ -n "$media_image" ] && [ "$media_image" != "$recorded_media_image" ]; then
			fail "WEBSITE_TEST_MEDIA_IMAGE does not match the existing disposable run"
		fi
	[ -d "$docker_config_dir" ] && [ ! -L "$docker_config_dir" ] || fail "run-scoped Docker config is missing or unsafe"
	[ -x "$atlas_wrapper" ] && [ ! -L "$atlas_wrapper" ] || fail "run-scoped Atlas wrapper is missing or unsafe"
	[ -f "$docker_wrapper" ] && [ -x "$docker_wrapper" ] && [ ! -L "$docker_wrapper" ] || fail "run-scoped Docker wrapper is missing or unsafe"
	export DOCKER_CONFIG="$docker_config_dir"
else
	[ -n "$media_image" ] || fail "set WEBSITE_TEST_MEDIA_IMAGE to a pinned media worker image"
	python3 - "$media_image" <<'PY' || fail "WEBSITE_TEST_MEDIA_IMAGE must be pinned by sha256 digest"
import re
import sys
if not re.fullmatch(r"(?:[^@\s]+@)?sha256:[a-f0-9]{64}", sys.argv[1]):
    raise SystemExit(1)
PY
	pg_port=${QA_PG_PORT:-55433}
	s3_api_port=${QA_S3_API_PORT:-59000}
	s3_console_port=${QA_S3_CONSOLE_PORT:-59001}
	for port in "$pg_port" "$s3_api_port" "$s3_console_port"; do
		case "$port" in
			''|*[!0-9]*) fail "QA ports must be integers" ;;
		esac
		[ "$port" -ge 1 ] && [ "$port" -le 65535 ] || fail "QA ports must be in 1..65535"
	done
	# Reserved working ports must never be occupied by a disposable QA stack;
	# tests/qa/browser/verify-target.sh enforces the same invariant.
	for port in "$pg_port" "$s3_api_port" "$s3_console_port"; do
		case "$port" in
			8080|5173|55432) fail "QA port $port collides with a reserved working port" ;;
		esac
	done

	pg_password=$(random_hex 24)
	runtime_password=$(random_hex 24)
	migration_password=$(random_hex 24)
	elevated_password=$(random_hex 24)
	s3_access_key="QA$(random_hex 12)"
	s3_secret_key=$(random_hex 24)
	bucket="zubrium-core-qa-$run_id"
	owner_result_db="zubrium_core_qa_owner_result_$run_id"
	[ "${#owner_result_db}" -le 63 ] || fail "run ID is too long for the disposable owner-result database name"
	repo_root=$(CDPATH= cd -- "$script_dir/../../.." && pwd -P) || fail "cannot resolve repository root"
	[ ! -e "$docker_config_dir" ] && [ ! -L "$docker_config_dir" ] || fail "run-scoped Docker config already exists"
	[ ! -e "$atlas_wrapper" ] && [ ! -L "$atlas_wrapper" ] || fail "run-scoped Atlas wrapper already exists"
	docker_binary=$(command -v docker) || fail "docker is not available"
	executor_host=${WEBSITE_QA_SANDBOX_DOCKER_HOST:-}
	executor_ca=${WEBSITE_QA_SANDBOX_DOCKER_CA_FILE:-}
	executor_cert=${WEBSITE_QA_SANDBOX_DOCKER_CLIENT_CERT_FILE:-}
	executor_key=${WEBSITE_QA_SANDBOX_DOCKER_CLIENT_KEY_FILE:-}
	[ -n "$executor_host" ] && [ -n "$executor_ca" ] && [ -n "$executor_cert" ] && [ -n "$executor_key" ] ||
		fail "set the run-scoped mTLS Docker executor endpoint and client files"
	python3 - "$tmp_root" "$executor_host" "$executor_ca" "$executor_cert" "$executor_key" <<'PY' || fail "invalid run-scoped Docker executor material"
import pathlib
import stat
import sys
import urllib.parse

root = pathlib.Path(sys.argv[1]).resolve()
endpoint = urllib.parse.urlsplit(sys.argv[2])
if endpoint.scheme != "tcp" or not endpoint.hostname or not endpoint.port or endpoint.username or endpoint.path or endpoint.query or endpoint.fragment:
    raise SystemExit("executor must be a tcp://host:port mTLS endpoint")
for index, raw in enumerate(sys.argv[3:]):
    path = pathlib.Path(raw)
    if not path.is_absolute() or path.is_symlink() or not path.is_file():
        raise SystemExit("executor TLS material must be regular run-scoped files")
    try:
        path.resolve().relative_to(root)
    except ValueError:
        raise SystemExit("executor TLS material must be under the run TMPDIR")
    mode = stat.S_IMODE(path.stat().st_mode)
    if index == 2 and mode & 0o077:
        raise SystemExit("executor client key must be owner-only")
    if index < 2 and mode & 0o022:
        raise SystemExit("executor CA/client certificate must not be group/world writable")
PY
	python3 - "$docker_config_dir" "$atlas_wrapper" "$repo_root/tests/qa/docker/atlas-wrapper.py" "$docker_context" "$docker_wrapper" "$script_dir/context_wrapper.py" "$docker_binary" "$executor_ca" "$executor_cert" "$executor_key" <<'PY' || fail "cannot prepare run-scoped Docker boundaries"
import json
import os
import pathlib
import shutil
import subprocess
import sys

config_dir = pathlib.Path(sys.argv[1])
wrapper = pathlib.Path(sys.argv[2])
bridge = pathlib.Path(sys.argv[3])
context = sys.argv[4]
docker_wrapper = pathlib.Path(sys.argv[5])
context_wrapper_helper = pathlib.Path(sys.argv[6])
docker_binary = pathlib.Path(sys.argv[7])
executor_files = [pathlib.Path(value) for value in sys.argv[8:11]]
created_config = False
created_wrapper = False
try:
    config_dir.mkdir(mode=0o700)
    created_config = True
    target = config_dir / "config.json"
    target.write_text(json.dumps({"auths": {}}), encoding="utf-8")
    target.chmod(0o600)
    tls_dir = config_dir / "sandbox-tls"
    tls_dir.mkdir(mode=0o700)
    for source, name in zip(executor_files, ("ca.pem", "client.pem", "client-key.pem")):
        destination = tls_dir / name
        shutil.copyfile(source, destination)
        destination.chmod(0o600)
    docker_home = pathlib.Path.home() / ".docker"
    for name in ("cli-plugins", "contexts"):
        source = docker_home / name
        if source.exists() or source.is_symlink():
            (config_dir / name).symlink_to(source)

    shim = f'''#!/usr/bin/env python3
import os
import runpy
os.environ["DOCKER_CONTEXT"] = {context!r}
os.environ["DOCKER_CONFIG"] = {str(config_dir)!r}
runpy.run_path({str(bridge)!r}, run_name="__main__")
'''
    wrapper.write_text(shim, encoding="utf-8")
    wrapper.chmod(0o700)
    created_wrapper = True

    wrapped = subprocess.run(
        [
            sys.executable,
            str(context_wrapper_helper),
            str(docker_wrapper),
            str(docker_binary),
            context,
            str(config_dir),
        ],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if wrapped.returncode:
        raise RuntimeError(wrapped.stderr.strip() or "cannot create run-scoped Docker wrapper")

    child_env = os.environ.copy()
    child_env["DOCKER_CONTEXT"] = context
    child_env["DOCKER_CONFIG"] = str(config_dir)
    checked = subprocess.run(
        ["docker", "--context", context, "context", "inspect", context],
        env=child_env,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
        text=True,
        check=False,
    )
    if checked.returncode:
        raise RuntimeError(checked.stderr.strip() or "selected Docker context is unavailable")
except Exception as error:
    if created_wrapper and wrapper.exists():
        wrapper.unlink()
    if created_config and config_dir.exists() and not config_dir.is_symlink():
        for child in list(config_dir.iterdir()):
            if child.is_symlink() or child.is_file():
                child.unlink()
            else:
                raise RuntimeError("unexpected child in failed Docker config setup: " + str(child))
        config_dir.rmdir()
    raise SystemExit(str(error))
PY
	export DOCKER_CONFIG="$docker_config_dir"

	umask 077
	tmp_env=$(mktemp "$tmp_root/website-qa-${run_id}.env.XXXXXX") || fail "cannot create a temporary env file"
	trap 'rm -f "$tmp_env"' EXIT HUP INT TERM
	cat > "$tmp_env" <<EOF
WEBSITE_TEST_RUN_ID=$run_id
COMPOSE_PROJECT_NAME=$project_name
WEBSITE_TEST_DISPOSABLE=1
QA_PG_PORT=$pg_port
QA_S3_API_PORT=$s3_api_port
QA_S3_CONSOLE_PORT=$s3_console_port
CORE_QA_POSTGRES_PASSWORD=$pg_password
CORE_QA_RUNTIME_PASSWORD=$runtime_password
CORE_QA_MIGRATION_PASSWORD=$migration_password
CORE_QA_ELEVATED_PASSWORD=$elevated_password
CORE_QA_OWNER_RESULT_DATABASE=$owner_result_db
TEST_CORE_OWNER_TASK_RESULT_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/$owner_result_db?sslmode=disable
CORE_QA_S3_MOCK=1
QA_S3_ACCESS_KEY=$s3_access_key
QA_S3_SECRET_KEY=$s3_secret_key
WEBSITE_TEST_S3_ACCESS_KEY=$s3_access_key
WEBSITE_TEST_S3_SECRET_KEY=$s3_secret_key
WEBSITE_TEST_S3_ENDPOINT=http://127.0.0.1:$s3_api_port
WEBSITE_TEST_S3_BUCKET=$bucket
WEBSITE_TEST_S3_REGION=us-east-1
WEBSITE_TEST_POSTGRES_DSN=postgres://core_qa_runtime:$runtime_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
WEBSITE_TEST_POSTGRES_MIGRATION_DSN=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
DOCKER_CONTEXT=$docker_context
DOCKER_CONFIG="$docker_config_dir"
WEBSITE_QA_DOCKER_CONTEXT=$docker_context
TEST_ATLAS_BINARY="$atlas_wrapper"
WEBSITE_TEST_DOCKER_BINARY="$docker_wrapper"
WEBSITE_TEST_SANDBOX_DOCKER_BINARY="$docker_binary"
WEBSITE_TEST_SANDBOX_DOCKER_HOST=$executor_host
WEBSITE_TEST_SANDBOX_DOCKER_CA_FILE="$docker_config_dir/sandbox-tls/ca.pem"
WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_CERT_FILE="$docker_config_dir/sandbox-tls/client.pem"
WEBSITE_TEST_SANDBOX_DOCKER_CLIENT_KEY_FILE="$docker_config_dir/sandbox-tls/client-key.pem"
WEBSITE_TEST_MEDIA_IMAGE=$media_image
CORE_QA_POSTGRES_DSN=postgres://core_qa_admin:$pg_password@127.0.0.1:$pg_port/postgres?sslmode=disable
CORE_QA_RUNTIME_DATABASE_URL=postgres://core_qa_runtime:$runtime_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
CORE_QA_MIGRATION_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
TEST_CORE_PLATFORM_DATABASE_URL=postgres://core_qa_runtime:$runtime_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
TEST_CORE_PLATFORM_MIGRATION_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
TEST_CORE_PLATFORM_ADMIN_DATABASE_URL=postgres://core_qa_admin:$pg_password@127.0.0.1:$pg_port/zubrium_core_qa_platform?sslmode=disable
TEST_CORE_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_core?sslmode=disable
TEST_CORE_BOOTSTRAP_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_bootstrap?sslmode=disable
TEST_CORE_MANAGER_RACE_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_manager_race?sslmode=disable
TEST_CORE_CREDENTIAL_RACE_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_credential_race?sslmode=disable
TEST_CORE_GROUPS_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_groups?sslmode=disable
TEST_CORE_SCHEMA_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_schema?sslmode=disable
TEST_CORE_DIRTY_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_dirty?sslmode=disable
TEST_CORE_ENGINE_DATA_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_engine_data?sslmode=disable
TEST_CORE_RUNTIME_ROLE_DATABASE_URL=postgres://core_qa_elevated:$elevated_password@127.0.0.1:$pg_port/zubrium_core_qa_runtime_role?sslmode=disable
TEST_CORE_RUNTIME_ROLE_MIGRATION_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_runtime_role?sslmode=disable
TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_cache_invalidation_reconnect?sslmode=disable
TEST_COORDINATOR_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_coordinator?sslmode=disable
TEST_COORDINATOR_WORKFLOW_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_coordinator_workflow?sslmode=disable
TEST_COORDINATOR_WORKFLOW_RACE_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_workflow_race?sslmode=disable
TEST_COORDINATOR_CLASS_CLAIM_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_class_claim?sslmode=disable
TEST_COORDINATOR_CHILDREN_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_children?sslmode=disable
TEST_COORDINATOR_CANCEL_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_cancel?sslmode=disable
TEST_COORDINATOR_STALE_CAPABILITY_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_stale_capability?sslmode=disable
TEST_COORDINATOR_RETRY_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_retry?sslmode=disable
TEST_COORDINATOR_JOIN_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_join?sslmode=disable
TEST_COORDINATOR_DELAYED_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_delayed?sslmode=disable
TEST_COORDINATOR_RESTART_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_restart?sslmode=disable
TEST_COORDINATOR_RESTART_PENDING_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_restart_pending?sslmode=disable
TEST_COORDINATOR_TAKEOVER_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_takeover?sslmode=disable
TEST_COORDINATOR_RETENTION_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_retention?sslmode=disable
TEST_COORDINATOR_DEPENDENCY_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_dependency?sslmode=disable
TEST_COORDINATOR_DEPENDENCY_WAIT_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_dependency_wait?sslmode=disable
TEST_COORDINATOR_EXHAUSTED_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_exhausted?sslmode=disable
TEST_COORDINATOR_ISOLATED_POOLS_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_isolated_pools?sslmode=disable
TEST_COORDINATOR_LIFECYCLE_DATABASE_URL=postgres://core_qa_migrator:$migration_password@127.0.0.1:$pg_port/zubrium_core_qa_coordinator_lifecycle?sslmode=disable
TEST_CORE_PLATFORM_S3_ENDPOINT=http://127.0.0.1:$s3_api_port
TEST_CORE_PLATFORM_S3_BUCKET=$bucket
TEST_CORE_PLATFORM_S3_ACCESS_KEY=$s3_access_key
TEST_CORE_PLATFORM_S3_SECRET_KEY=$s3_secret_key
TEST_CORE_S3_ENDPOINT=http://127.0.0.1:$s3_api_port
TEST_CORE_S3_BUCKET=$bucket
TEST_CORE_S3_ACCESS_KEY=$s3_access_key
TEST_CORE_S3_SECRET_KEY=$s3_secret_key
EOF

	if ln "$tmp_env" "$env_file" 2>/dev/null; then
		:
	else
		[ -e "$env_file" ] || fail "cannot create the private env file"
		[ ! -L "$env_file" ] || fail "refusing a symlinked private env file: $env_file"
		recorded_run_id=$(read_env_value WEBSITE_TEST_RUN_ID "$env_file")
		[ "$recorded_run_id" = "$run_id" ] || fail "existing private env file belongs to another run"
		require_env_keys "$env_file" $all_env_keys
	fi
	rm -f "$tmp_env"
	trap - EXIT HUP INT TERM
	chmod 600 "$env_file" || fail "cannot restrict permissions on the private env file"
fi

cleanup_on_failure() {
	status=$?
	trap - EXIT HUP INT TERM
	if [ "$status" -ne 0 ]; then
		docker_cmd compose --env-file "$env_file" -f "$compose_file" \
			--project-name "$project_name" down --volumes --remove-orphans >/dev/null 2>&1 || true
	fi
	exit "$status"
}
trap cleanup_on_failure EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

printf '%s\n' "==> starting disposable QA stack (run: $run_id)"
[ "$raw_run_id" = "$run_id" ] || printf '%s\n' "==> normalized run ID to: $run_id"
docker_cmd compose --env-file "$env_file" -f "$compose_file" \
	--project-name "$project_name" up -d --wait --wait-timeout "$wait_timeout"

printf '%s\n' "==> preparing disposable MinIO bucket"
s3_endpoint=$(read_env_value WEBSITE_TEST_S3_ENDPOINT "$env_file")
s3_bucket=$(read_env_value WEBSITE_TEST_S3_BUCKET "$env_file")
s3_access_key=$(read_env_value WEBSITE_TEST_S3_ACCESS_KEY "$env_file")
s3_secret_key=$(read_env_value WEBSITE_TEST_S3_SECRET_KEY "$env_file")
WEBSITE_TEST_S3_ENDPOINT="$s3_endpoint" \
WEBSITE_TEST_S3_BUCKET="$s3_bucket" \
WEBSITE_TEST_S3_ACCESS_KEY="$s3_access_key" \
WEBSITE_TEST_S3_SECRET_KEY="$s3_secret_key" \
	python3 "$bucket_helper"

trap - EXIT HUP INT TERM
printf '%s\n' "==> disposable QA stack ready (run: $run_id)"
printf '%s\n' "private env file: $env_file"
printf '%s\n' "load it with: set -a; . \"$env_file\"; set +a"
printf '%s\n' "teardown: \"$script_dir/down.sh\" $run_id"
