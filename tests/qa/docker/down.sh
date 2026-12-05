#!/usr/bin/env sh
# Remove only the containers, network and tmpfs data of one disposable QA run.
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_file="$script_dir/compose.yaml"
tmp_root=${TMPDIR:-/tmp}
docker_context=${DOCKER_CONTEXT:-}
case "$docker_context" in
	''|*[!a-zA-Z0-9._-]*) printf '%s\n' "down: set DOCKER_CONTEXT to the verified disposable Docker context" >&2; exit 1 ;;
esac
[ "$docker_context" != default ] || { printf '%s\n' "down: default Docker context is forbidden for destructive QA" >&2; exit 1; }
export DOCKER_CONTEXT="$docker_context"

docker_cmd() {
	docker --context "$docker_context" "$@"
}

usage() {
	printf '%s\n' "usage: $0 [RUN_ID]" >&2
	printf '%s\n' "RUN_ID defaults to WEBSITE_TEST_RUN_ID; no wildcards or global cleanup are accepted." >&2
}

fail() {
	printf '%s\n' "down: $*" >&2
	exit 1
}

[ "$#" -le 1 ] || { usage; exit 64; }
command -v docker >/dev/null 2>&1 || fail "docker is not available"
[ -f "$compose_file" ] || fail "compose file not found: $compose_file"
[ -d "$tmp_root" ] || fail "TMPDIR does not exist: $tmp_root"

normalize_run_id() {
	printf '%s' "$1" |
		tr '[:upper:]' '[:lower:]' |
		tr -c 'a-z0-9_-' '-' |
		sed 's/^-*//; s/-*$//'
}

read_env_value() {
	sed -n "s/^$1=//p" "$2" | sed -n '1p'
}

raw_run_id=${1:-${WEBSITE_TEST_RUN_ID:-}}
[ -n "$raw_run_id" ] || { usage; exit 64; }
run_id=$(normalize_run_id "$raw_run_id")
[ -n "$run_id" ] || fail "RUN_ID has no usable characters"
project_name="website-qa-$run_id"
env_file="$tmp_root/website-qa-${run_id}.env"
docker_config_dir="$tmp_root/website-qa-docker-config-$run_id"
atlas_wrapper="$tmp_root/website-qa-atlas-wrapper-$run_id.py"
docker_wrapper="$docker_config_dir/context-wrapper"

if [ -L "$env_file" ]; then
	fail "refusing a symlinked private env file: $env_file"
fi

if [ -f "$env_file" ]; then
	chmod 600 "$env_file" || fail "cannot restrict permissions on the private env file"
	recorded_run_id=$(read_env_value WEBSITE_TEST_RUN_ID "$env_file")
	[ "$recorded_run_id" = "$run_id" ] || fail "private env file belongs to another run"
	recorded_context=$(read_env_value WEBSITE_QA_DOCKER_CONTEXT "$env_file")
	[ "$recorded_context" = "$docker_context" ] || fail "DOCKER_CONTEXT does not match the disposable run"
	recorded_docker_config=$(read_env_value DOCKER_CONFIG "$env_file")
	[ "$recorded_docker_config" = "\"$docker_config_dir\"" ] || fail "private env file has an unexpected Docker config path"
	recorded_atlas_wrapper=$(read_env_value TEST_ATLAS_BINARY "$env_file")
	[ "$recorded_atlas_wrapper" = "\"$atlas_wrapper\"" ] || fail "private env file has an unexpected Atlas wrapper path"
	recorded_docker_wrapper=$(read_env_value WEBSITE_TEST_DOCKER_BINARY "$env_file")
	[ "$recorded_docker_wrapper" = "\"$docker_wrapper\"" ] || fail "private env file has an unexpected Docker wrapper path"
	[ -d "$docker_config_dir" ] && [ ! -L "$docker_config_dir" ] || fail "run-scoped Docker config is missing or unsafe"
	[ -f "$docker_config_dir/config.json" ] && [ ! -L "$docker_config_dir/config.json" ] || fail "run-scoped Docker config file is missing or unsafe"
	[ -x "$atlas_wrapper" ] && [ ! -L "$atlas_wrapper" ] || fail "run-scoped Atlas wrapper is missing or unsafe"
	[ -f "$docker_wrapper" ] && [ -x "$docker_wrapper" ] && [ ! -L "$docker_wrapper" ] || fail "run-scoped Docker wrapper is missing or unsafe"
	export DOCKER_CONFIG="$docker_config_dir"
	set -- --env-file "$env_file"
	using_private_env=1
else
	# Compose needs non-secret interpolation values even when only tearing down.
	umask 077
	placeholder_env=$(mktemp "$tmp_root/website-qa-${run_id}.down.XXXXXX") || fail "cannot create a temporary env file"
	trap 'rm -f "$placeholder_env"' EXIT HUP INT TERM
	cat > "$placeholder_env" <<EOF
WEBSITE_TEST_RUN_ID=$run_id
COMPOSE_PROJECT_NAME=$project_name
QA_PG_PORT=55433
QA_S3_API_PORT=59000
QA_S3_CONSOLE_PORT=59001
CORE_QA_POSTGRES_PASSWORD=teardown-placeholder
CORE_QA_RUNTIME_PASSWORD=teardown-placeholder
CORE_QA_MIGRATION_PASSWORD=teardown-placeholder
CORE_QA_ELEVATED_PASSWORD=teardown-placeholder
CORE_QA_OWNER_RESULT_DATABASE=zubrium_core_qa_owner_result_$run_id
QA_S3_ACCESS_KEY=TEARDOWNPLACEHOLDER
QA_S3_SECRET_KEY=teardown-placeholder
EOF
	set -- --env-file "$placeholder_env"
	using_private_env=0
fi

docker_cmd context inspect "$docker_context" >/dev/null 2>&1 || fail "selected Docker context is unavailable"

printf '%s\n' "==> removing disposable QA stack (run: $run_id)"
docker_cmd compose "$@" -f "$compose_file" --project-name "$project_name" \
	down --volumes --remove-orphans

trap - EXIT HUP INT TERM
if [ "$using_private_env" -eq 1 ]; then
	python3 - "$docker_config_dir" "$atlas_wrapper" "$HOME/.docker" <<'PY' || fail "refusing to remove unexpected run-scoped Docker files"
import pathlib
import sys

config_dir = pathlib.Path(sys.argv[1])
wrapper = pathlib.Path(sys.argv[2])
docker_home = pathlib.Path(sys.argv[3])
if config_dir.is_symlink() or not config_dir.is_dir():
    raise SystemExit("Docker config is not a real run-scoped directory")
if wrapper.is_symlink() or not wrapper.is_file():
    raise SystemExit("Atlas wrapper is not a regular run-scoped file")
docker_wrapper = config_dir / "context-wrapper"
if docker_wrapper.is_symlink() or not docker_wrapper.is_file() or not docker_wrapper.stat().st_mode & 0o111:
    raise SystemExit("Docker wrapper is not a regular executable run-scoped file")
allowed = {"config.json", "context-wrapper", "sandbox-tls"}
for name in ("contexts", "cli-plugins"):
    child = config_dir / name
    if child.is_symlink():
        if child.readlink() != docker_home / name:
            raise SystemExit("unexpected Docker config symlink: " + str(child))
        allowed.add(name)
    elif child.exists():
        raise SystemExit("unexpected Docker config entry: " + str(child))
children = list(config_dir.iterdir())
if {child.name for child in children} != allowed:
    raise SystemExit("unexpected contents in run-scoped Docker config")
config = config_dir / "config.json"
if config.is_symlink() or not config.is_file():
    raise SystemExit("Docker config.json is not a regular file")
tls_dir = config_dir / "sandbox-tls"
if tls_dir.is_symlink() or not tls_dir.is_dir():
    raise SystemExit("sandbox TLS directory is not a regular run-scoped directory")
if {child.name for child in tls_dir.iterdir()} != {"ca.pem", "client.pem", "client-key.pem"}:
    raise SystemExit("unexpected contents in run-scoped sandbox TLS directory")
for child in tls_dir.iterdir():
    if child.is_symlink() or not child.is_file():
        raise SystemExit("sandbox TLS material is not a regular file")
    if child.name == "client-key.pem" and child.stat().st_mode & 0o077:
        raise SystemExit("sandbox client key permissions are too broad")
for child in children:
    if child == tls_dir:
        for tls_file in tls_dir.iterdir():
            tls_file.unlink()
        tls_dir.rmdir()
    else:
        child.unlink()
config_dir.rmdir()
wrapper.unlink()
PY
	rm -f "$env_file"
	printf '%s\n' "==> removed private env, Docker config and Atlas wrapper for run $run_id"
else
	rm -f "$placeholder_env"
fi
printf '%s\n' "==> disposable QA stack removed (run: $run_id)"
