#!/usr/bin/env bash
# acceptance-scenario: WEB-038
# Force a process crash after Core committed Start but before Website
# committed its receipt, then prove full-profile startup gates readiness while
# recovery reconciles the durable build.
set -euo pipefail

required() {
	local name=$1
	local value=${!name:-}
	[ -n "$value" ] || { printf 'WEB-038: missing %s\n' "$name" >&2; exit 64; }
	printf '%s' "$value"
}

docker_bin=$(required WEBSITE_QA_DOCKER_BINARY)
postgres_container=$(required WEBSITE_QA_POSTGRES_CONTAINER)
postgres_password=$(required WEBSITE_QA_POSTGRES_PASSWORD)
admin_port=$(required WEBSITE_QA_ADMIN_PORT)
public_port=$(required WEBSITE_QA_PUBLIC_PORT)
initial_pid=$(required WEBSITE_QA_PRODUCT_PID)
product_binary=$(required WEBSITE_QA_PRODUCT_BINARY)
product_config=$(required WEBSITE_QA_PRODUCT_CONFIG)
product_cwd=$(required WEBSITE_QA_PRODUCT_CWD)
forms_service_env_file=$(required WEBSITE_QA_FORMS_SERVICE_ENV_FILE)
evidence_dir=$(required WEBSITE_QA_EVIDENCE_DIR)
checkout=$(required WEBSITE_QA_CHECKOUT)
run_id=$(required WEBSITE_QA_RUN_ID)
state_file=$(required WEBSITE_QA_STATE_FILE)
credential=$(required WEBSITE_QA_SERVICE_CREDENTIAL)

[[ "$run_id" =~ ^[a-z0-9-]{1,28}$ ]] || { printf 'WEB-038: invalid run ID\n' >&2; exit 64; }
[[ "$admin_port" =~ ^[0-9]+$ && "$public_port" =~ ^[0-9]+$ ]] || { printf 'WEB-038: invalid listener port\n' >&2; exit 64; }
[ -x "$docker_bin" ] && [ -x "$product_binary" ] && [ -f "$product_config" ] && [ -f "$state_file" ] || {
	printf 'WEB-038: run-scoped executable/config/state is missing\n' >&2
	exit 1
}
expected_forms_service_env_file="$(dirname "$product_cwd")/forms-service.env"
[[ "$forms_service_env_file" = "$expected_forms_service_env_file" ]] &&
	[ -f "$forms_service_env_file" ] && [ ! -L "$forms_service_env_file" ] || {
	printf 'WEB-038: Forms credential file is not the exact run-scoped regular file\n' >&2
	exit 1
}
if ! python3 - "$forms_service_env_file" <<'PY'
import os, pathlib, stat, sys
path = pathlib.Path(sys.argv[1])
mode = stat.S_IMODE(path.stat().st_mode)
if mode & 0o077 or path.stat().st_uid != os.getuid():
    raise SystemExit(1)
PY
then
	printf 'WEB-038: Forms credential file permissions are not private\n' >&2
	exit 1
fi

resource_run_id=$(printf '%s' "$run_id" | tr '-' '_')
recovery_schema="qa_${resource_run_id}"
recovery_trigger="website_build_receipt_${resource_run_id}"
product_pid=''
recovery_lock_pid=''
recovery_lock_fifo=''
recovery_lock_fd_open=0
preserve_product=0

release_recovery_lock() {
	if [ "$recovery_lock_fd_open" -eq 1 ]; then
		printf 'ROLLBACK;\n\\q\n' >&3 2>/dev/null || true
		exec 3>&- || true
		recovery_lock_fd_open=0
	fi
	if [ -n "$recovery_lock_pid" ]; then
		for _ in $(seq 1 20); do
			kill -0 "$recovery_lock_pid" >/dev/null 2>&1 || break
			sleep 0.1
		done
		kill -TERM "$recovery_lock_pid" >/dev/null 2>&1 || true
		wait "$recovery_lock_pid" 2>/dev/null || true
		recovery_lock_pid=''
	fi
	if [ -n "$recovery_lock_fifo" ] && [ -p "$recovery_lock_fifo" ]; then
		rm -f "$recovery_lock_fifo"
	fi
}

cleanup() {
	local status=$?
	trap - EXIT HUP INT TERM
	release_recovery_lock
	if [ "$preserve_product" -ne 1 ] && [ -n "$product_pid" ]; then
		kill -TERM "$product_pid" >/dev/null 2>&1 || true
		for _ in $(seq 1 10); do
			kill -0 "$product_pid" >/dev/null 2>&1 || break
			sleep 0.5
		done
		kill -KILL "$product_pid" >/dev/null 2>&1 || true
	fi
	if [ "$preserve_product" -ne 1 ] && [ "$status" -eq 0 ]; then status=1; fi
	exit "$status"
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

docker_psql() {
	"$docker_bin" exec -e PGPASSWORD="$postgres_password" "$postgres_container" \
		psql -X -U core_qa_admin -d zubrium_core_qa_platform "$@"
}

docker_psql_stdin() {
	"$docker_bin" exec -i -e PGPASSWORD="$postgres_password" "$postgres_container" \
		psql -X -U core_qa_admin -d zubrium_core_qa_platform "$@"
}

route_id=$(python3 - "$state_file" <<'PY'
import json, sys
state = json.load(open(sys.argv[1], encoding="utf-8"))
print(state["routes"][0]["id"])
PY
)
started_at=$(docker_psql -Atq -c "SELECT clock_timestamp()")
printf 'started_at=%s\nroute_id=%s\n' "$started_at" "$route_id" >"$evidence_dir/website-build-recovery-trigger-observation.log"

docker_psql_stdin -v ON_ERROR_STOP=1 >"$evidence_dir/website-build-recovery-trigger-install.log" 2>&1 <<SQL
DO \$\$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = '$recovery_schema') THEN
    RAISE EXCEPTION 'WEB-038 run schema already exists';
  END IF;
END
\$\$;
CREATE SCHEMA $recovery_schema AUTHORIZATION core_qa_admin;
CREATE TABLE $recovery_schema.recovery_gate (hold_updates boolean NOT NULL);
INSERT INTO $recovery_schema.recovery_gate VALUES (true);
CREATE FUNCTION $recovery_schema.hold_build_receipt() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, $recovery_schema AS \$\$
DECLARE hold_enabled boolean;
BEGIN
  -- Engine-data storage identity is "website". The workflow owner class ID
  -- is "engine.website" and is intentionally queried separately below.
  IF NEW.engine_id = 'website' AND NEW.namespace = 'website/builds'
     AND NEW.scope_type = 'job' AND NEW.scope_id = 'build'
     AND NEW.index_data->>'record_type' = 'build' AND NEW.index_data->>'state' = 'resolving' THEN
    SELECT hold_updates INTO hold_enabled FROM $recovery_schema.recovery_gate LIMIT 1;
    IF COALESCE(hold_enabled, false) THEN
      PERFORM pg_catalog.pg_sleep(300);
    END IF;
  END IF;
  RETURN NEW;
END
\$\$;
CREATE TRIGGER $recovery_trigger BEFORE UPDATE ON engine_data.records
FOR EACH ROW EXECUTE FUNCTION $recovery_schema.hold_build_receipt();
SQL
trigger_count=$(docker_psql -Atq -c "SELECT count(*) FROM pg_trigger t
	JOIN pg_class c ON c.oid=t.tgrelid
	JOIN pg_namespace n ON n.oid=c.relnamespace
	WHERE NOT t.tgisinternal AND n.nspname='engine_data' AND c.relname='records'
	AND t.tgname='$recovery_trigger'")
[ "$trigger_count" = "1" ] || {
	printf 'WEB-038: expected one run-scoped PostgreSQL trigger, got %s\n' "$trigger_count" >&2
	exit 1
}
printf 'trigger=%s\ntrigger_count=%s\nstorage_engine_id=website\n' \
	"$recovery_trigger" "$trigger_count" >>"$evidence_dir/website-build-recovery-trigger-install.log"

(
	cd "$checkout/tests/e2e"
	E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
	E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
	E2E_BOOTSTRAP_CREDENTIAL="$credential" \
	E2E_RUN_ID="$run_id" \
	E2E_STATE_FILE="$state_file" \
		node setup.mjs build-recovery-start
) >"$evidence_dir/website-build-recovery-request.log" 2>&1 &
request_pid=$!

sleep_pid=''
for _ in $(seq 1 240); do
	sleep_pid=$(docker_psql -Atq -c "SELECT pid FROM pg_stat_activity
		WHERE datname = current_database() AND state = 'active' AND wait_event = 'PgSleep'
			AND query ILIKE 'UPDATE engine_data.records%' LIMIT 1" \
		2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
	if [ -n "$sleep_pid" ]; then
		printf 'observed_pg_sleep_pid=%s\n' "$sleep_pid" >>"$evidence_dir/website-build-recovery-trigger-observation.log"
		break
	fi
	if ! kill -0 "$request_pid" >/dev/null 2>&1; then
		if wait "$request_pid"; then request_exit=0; else request_exit=$?; fi
		cat "$evidence_dir/website-build-recovery-request.log" >&2 || true
		printf 'WEB-038: build request exited (%s) before the durable lost-ack state was observed\n' "$request_exit" >&2
		exit 1
	fi
	sleep 0.5
done
[ -n "$sleep_pid" ] || {
	tail -n 40 "$evidence_dir/website-build-recovery-trigger-observation.log" >&2 || true
	printf 'WEB-038: no active build-record update reached the run-scoped PostgreSQL gate\n' >&2
	exit 1
}

admin_listener_pid=$(lsof -nP -t -iTCP:"$admin_port" -sTCP:LISTEN || true)
public_listener_pid=$(lsof -nP -t -iTCP:"$public_port" -sTCP:LISTEN || true)
[ "$admin_listener_pid" = "$initial_pid" ] && [ "$public_listener_pid" = "$initial_pid" ] || {
	printf 'WEB-038: refusing to terminate a PID that does not own both run-scoped listeners\n' >&2
	exit 1
}
kill -KILL "$initial_pid"
if wait "$request_pid"; then request_exit=0; else request_exit=$?; fi
printf 'product_exit=137\nrequest_exit=%s\n' "$request_exit" >"$evidence_dir/website-build-recovery-initial.txt"
backend_terminated=$(docker_psql -Atq -c "SELECT pg_terminate_backend(pid)
	FROM pg_stat_activity WHERE pid=$sleep_pid AND datname=current_database()
		AND state='active' AND wait_event='PgSleep'
		AND query ILIKE 'UPDATE engine_data.records%'" \
	2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
printf 'postgres_backend_terminated=%s\n' "${backend_terminated:-already_closed}" \
	>>"$evidence_dir/website-build-recovery-initial.txt"
sleep_count=1
for _ in $(seq 1 60); do
	sleep_count=$(docker_psql -Atq -c "SELECT count(*) FROM pg_stat_activity
		WHERE pid=$sleep_pid AND datname=current_database()
			AND query ILIKE 'UPDATE engine_data.records%'" \
		2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
	[ "${sleep_count:-1}" = "0" ] && break
	sleep 0.5
done
[ "${sleep_count:-1}" = "0" ] || { printf 'WEB-038: disposable PostgreSQL did not release the crashed process backend\n' >&2; exit 1; }
recovery_build_id=$(docker_psql -Atq -c "SELECT b.payload->>'id'
	FROM engine_data.records b
	WHERE b.engine_id = 'website' AND b.namespace = 'website/builds'
		AND b.scope_type = 'job' AND b.scope_id = 'build'
		AND b.index_data->>'record_type' = 'build' AND b.index_data->>'state' = 'queued'
		AND b.payload->'trusted_input'->>'route_id' = '$route_id'
		AND b.created_at >= TIMESTAMPTZ '$started_at'
	ORDER BY b.created_at DESC LIMIT 1" 2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
[[ "$recovery_build_id" =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$ ]] || {
	docker_psql -Atq -c "SELECT engine_id||'|'||record_key||'|'||COALESCE(index_data->>'state','')||'|'||COALESCE(payload->>'id','')||'|'||COALESCE(payload->'trusted_input'->>'route_id','')||'|'||created_at::text
		FROM engine_data.records WHERE namespace='website/builds' AND scope_type='job' AND scope_id='build'
		ORDER BY created_at DESC LIMIT 10" \
		>>"$evidence_dir/website-build-recovery-trigger-observation.log" 2>&1 || true
	printf 'WEB-038: no queued Website build with an accepted Coordinator Start survived process termination\n' >&2
	exit 1
}
workflow_key=$(python3 - "$recovery_build_id" <<'PY'
import hashlib, sys
material = b"engine.website\x00build/" + sys.argv[1].encode("ascii")
print(hashlib.sha256(material).hexdigest())
PY
)
recovery_workflow_id=$(docker_psql -Atq -c "SELECT workflow_id::text
	FROM coordination.workflows WHERE owner_class_id='engine.website'
		AND idempotency_key='$workflow_key' LIMIT 1" \
	2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
[[ "$recovery_workflow_id" =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$ ]] || {
	docker_psql -Atq -c "SELECT owner_class_id||'|'||idempotency_key||'|'||workflow_id::text
		FROM coordination.workflows WHERE owner_class_id='engine.website'
		ORDER BY created_at DESC LIMIT 10" \
		>>"$evidence_dir/website-build-recovery-trigger-observation.log" 2>&1 || true
	printf 'WEB-038: accepted Coordinator Start has no durable owner-scoped workflow row\n' >&2
	exit 1
}
workflow_count=$(docker_psql -Atq -c "SELECT count(*) FROM coordination.workflows
	WHERE owner_class_id = 'engine.website' AND idempotency_key = '$workflow_key'")
[ "$workflow_count" = "1" ] || { printf 'WEB-038: expected one durable Coordinator workflow, got %s\n' "$workflow_count" >&2; exit 1; }
printf 'workflow_idempotency_key_sha256=%s\n' "$workflow_key" \
	>>"$evidence_dir/website-build-recovery-initial.txt"
printf 'phase=lost-coordinator-ack\nbuild_id=%s\nworkflow_id=%s\nworkflow_count=%s\nwebsite_state=queued\npostgres_pid=%s\npostgres_wait_event=PgSleep\nproduct_exit=137\nrequest_exit=%s\n' \
	"$recovery_build_id" "$recovery_workflow_id" "$workflow_count" "$sleep_pid" "$request_exit" \
	>>"$evidence_dir/website-build-recovery-initial.txt"

# The fault-injection objects live only long enough to create the lost ACK.
# Remove them before product startup so Core's clean-schema guard sees exactly
# the Atlas-managed schemas and relations it is supposed to see.
docker_psql -v ON_ERROR_STOP=1 -c "DROP TRIGGER $recovery_trigger ON engine_data.records; DROP SCHEMA $recovery_schema CASCADE" \
	>"$evidence_dir/website-build-recovery-trigger-cleanup.log" 2>&1
printf 'phase=removed-before-startup-recovery\ntrigger=%s\nschema=%s\n' \
	"$recovery_trigger" "$recovery_schema" \
	>>"$evidence_dir/website-build-recovery-trigger-cleanup.log"

# Hold only the recovered build row in a long-lived PostgreSQL transaction.
# This gates the real recovery UPDATE without adding non-Core schemas, tables,
# or functions that would violate the Atlas clean-database invariant.
recovery_lock_fifo="$evidence_dir/website-build-recovery-row-lock.fifo"
recovery_lock_log="$evidence_dir/website-build-recovery-row-lock-session.log"
mkfifo "$recovery_lock_fifo"
chmod 600 "$recovery_lock_fifo"
"$docker_bin" exec -i -e PGPASSWORD="$postgres_password" "$postgres_container" \
	psql -X -qAt -v ON_ERROR_STOP=1 -U core_qa_admin -d zubrium_core_qa_platform \
	<"$recovery_lock_fifo" >"$recovery_lock_log" 2>&1 &
recovery_lock_pid=$!
exec 3>"$recovery_lock_fifo"
recovery_lock_fd_open=1
printf '%s\n' \
	'BEGIN;' \
	"SELECT record_key FROM engine_data.records WHERE engine_id='website' AND namespace='website/builds' AND scope_type='job' AND scope_id='build' AND record_key='build/$recovery_build_id' FOR UPDATE;" \
	'\echo WEB038_ROW_LOCK_ACQUIRED' >&3
for _ in $(seq 1 100); do
	grep -qF 'WEB038_ROW_LOCK_ACQUIRED' "$recovery_lock_log" && break
	if ! kill -0 "$recovery_lock_pid" >/dev/null 2>&1; then
		cat "$recovery_lock_log" >&2 || true
		printf 'WEB-038: PostgreSQL did not acquire the run-specific recovery row lock\n' >&2
		exit 1
	fi
	sleep 0.1
done
grep -qF "build/$recovery_build_id" "$recovery_lock_log" &&
	grep -qF 'WEB038_ROW_LOCK_ACQUIRED' "$recovery_lock_log" || {
	cat "$recovery_lock_log" >&2 || true
	printf 'WEB-038: timed out acquiring the run-specific recovery row lock\n' >&2
	exit 1
}

for port in "$admin_port" "$public_port"; do
	for _ in $(seq 1 60); do
		if ! lsof -nP -t -iTCP:"$port" -sTCP:LISTEN >/dev/null; then break; fi
		sleep 0.25
	done
	if lsof -nP -t -iTCP:"$port" -sTCP:LISTEN >/dev/null; then
		printf 'WEB-038: crashed process still owns listener %s\n' "$port" >&2
		exit 1
	fi
done
start_product() {
	local phase=$1
	(
		. "$forms_service_env_file"
		cd "$product_cwd"
		exec "$product_binary" --suppress-bootstrap-secret --config "$product_config"
	) >"$evidence_dir/server-$phase.log" 2>&1 &
	product_pid=$!
	printf '%s\n' "$product_pid" >"$evidence_dir/website-build-recovery-server.pid"
}

ready_status() {
	python3 - "$admin_port" <<'PY'
import http.client, sys
connection = None
try:
    connection = http.client.HTTPConnection("127.0.0.1", int(sys.argv[1]), timeout=2)
    connection.request("GET", "/readyz", headers={"Cache-Control": "no-store"})
    response = connection.getresponse()
    response.read()
    print(response.status)
except Exception:
    print("unavailable")
finally:
    if connection is not None:
        connection.close()
PY
}

start_product build-recovery
recovery_lock_observation=''
for _ in $(seq 1 120); do
	recovery_lock_observation=$(docker_psql -Atq -c "SELECT concat(pid, '|', COALESCE(wait_event_type,''), '|', COALESCE(wait_event,'')) FROM pg_stat_activity
		WHERE datname = current_database() AND state = 'active' AND wait_event_type = 'Lock'
		AND query ILIKE 'UPDATE engine_data.records SET payload=%' LIMIT 1" \
		2>>"$evidence_dir/website-build-recovery-trigger-observation.log" || true)
	[ -n "$recovery_lock_observation" ] && break
	if ! kill -0 "$product_pid" >/dev/null 2>&1; then
		tail -n 60 "$evidence_dir/server-build-recovery.log" >&2
		printf 'WEB-038: product exited before startup recovery reached the gate\n' >&2
		exit 1
	fi
	sleep 0.5
done
[ -n "$recovery_lock_observation" ] || { printf 'WEB-038: startup did not block on the queued build row\n' >&2; exit 1; }
ready_during_recovery=$(ready_status)
[ "$ready_during_recovery" != "204" ] || { printf 'WEB-038: readiness opened before queue recovery completed\n' >&2; exit 1; }
printf 'phase=startup-recovery-gated\nreadyz=%s\npostgres_lock_observation=%s\n' \
	"$ready_during_recovery" "$recovery_lock_observation" \
	>"$evidence_dir/website-build-recovery-readiness.txt"
printf 'COMMIT;\n\\q\n' >&3
exec 3>&-
recovery_lock_fd_open=0
if wait "$recovery_lock_pid"; then
	recovery_lock_pid=''
else
	printf 'WEB-038: PostgreSQL recovery row-lock session failed while committing\n' >&2
	exit 1
fi
rm -f "$recovery_lock_fifo"
recovery_lock_fifo=''
printf 'phase=committed-row-lock\nquery=exact Website build recovery record\n' \
	>"$evidence_dir/website-build-recovery-gate-release.log"

wait_ready() {
	python3 - "$admin_port" <<'PY'
import http.client, sys, time
deadline = time.monotonic() + 180
while time.monotonic() < deadline:
    connection = None
    try:
        connection = http.client.HTTPConnection("127.0.0.1", int(sys.argv[1]), timeout=3)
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
    time.sleep(0.5)
raise SystemExit(1)
PY
}
wait_ready || { tail -n 80 "$evidence_dir/server-build-recovery.log" >&2; printf 'WEB-038: recovered product did not become ready\n' >&2; exit 1; }
ready_after_recovery=$(ready_status)
[ "$ready_after_recovery" = "204" ] || { printf 'WEB-038: recovered product readiness returned %s, expected 204\n' "$ready_after_recovery" >&2; exit 1; }
printf 'phase=startup-recovery-complete\nreadyz=%s\n' "$ready_after_recovery" \
	>>"$evidence_dir/website-build-recovery-readiness.txt"
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$credential" \
		E2E_RUN_ID="$run_id" \
		E2E_STATE_FILE="$state_file" \
		E2E_BUILD_RECOVERY_ID="$recovery_build_id" \
			node setup.mjs build-recovery-assert
	) \
	>"$evidence_dir/website-build-recovery-build.log" 2>&1 || {
	tail -n 60 "$evidence_dir/website-build-recovery-build.log" >&2
	printf 'WEB-038: production prerender did not complete and replay the recovered build\n' >&2
	exit 1
}

stop_product() {
	local pid=$1
	kill -TERM "$pid" >/dev/null 2>&1 || true
	for _ in $(seq 1 30); do
		kill -0 "$pid" >/dev/null 2>&1 || break
		sleep 0.5
	done
	kill -KILL "$pid" >/dev/null 2>&1 || true
	for port in "$admin_port" "$public_port"; do
		for _ in $(seq 1 60); do
			lsof -nP -t -iTCP:"$port" -sTCP:LISTEN >/dev/null || break
			sleep 0.25
		done
		if lsof -nP -t -iTCP:"$port" -sTCP:LISTEN >/dev/null; then
			printf 'WEB-038: listener %s did not close before restart\n' "$port" >&2
			return 1
		fi
	done
}

stop_product "$product_pid"
start_product build-recovery-restart
wait_ready || { tail -n 80 "$evidence_dir/server-build-recovery-restart.log" >&2; printf 'WEB-038: second full-profile restart did not become ready\n' >&2; exit 1; }
second_restart_ready=$(ready_status)
[ "$second_restart_ready" = "204" ] || { printf 'WEB-038: second full-profile readiness returned %s, expected 204\n' "$second_restart_ready" >&2; exit 1; }
printf 'phase=second-full-process-restart\nreadyz=%s\n' "$second_restart_ready" \
	>"$evidence_dir/website-build-recovery-restart-readiness.txt"
	(
		cd "$checkout/tests/e2e"
		E2E_ADMIN_URL="http://127.0.0.1:$admin_port" \
		E2E_PUBLIC_URL="http://127.0.0.1:$public_port" \
		E2E_BOOTSTRAP_CREDENTIAL="$credential" \
		E2E_RUN_ID="$run_id" \
		E2E_STATE_FILE="$state_file" \
		E2E_BUILD_RECOVERY_ID="$recovery_build_id" \
			node setup.mjs build-recovery-assert
	) \
	>"$evidence_dir/website-build-recovery-replay.log" 2>&1 || {
	tail -n 60 "$evidence_dir/website-build-recovery-replay.log" >&2
	printf 'WEB-038: second restart changed the recovered Website build\n' >&2
	exit 1
}
recovery_final=$(docker_psql -Atq -c "SELECT concat_ws('|',
	COALESCE(b.payload->>'workflow_id',''), b.index_data->>'state',
	(SELECT count(*)::text FROM coordination.workflows w
	 WHERE w.owner_class_id='engine.website' AND w.idempotency_key='$workflow_key'),
	(SELECT count(*)::text FROM coordination.workflows w
	 WHERE w.workflow_id::text = b.payload->>'workflow_id'))
	FROM engine_data.records b
	WHERE b.engine_id='website' AND b.namespace='website/builds'
	 AND b.scope_type='job' AND b.scope_id='build' AND b.record_key='build/$recovery_build_id'")
IFS='|' read -r final_workflow_id final_build_state final_workflow_count final_identity_count <<<"$recovery_final"
[ "$final_workflow_id" = "$recovery_workflow_id" ] || { printf 'WEB-038: workflow identity changed during recovery\n' >&2; exit 1; }
[ "$final_workflow_count" = "1" ] && [ "$final_identity_count" = "1" ] || { printf 'WEB-038: duplicate or missing Coordinator workflow\n' >&2; exit 1; }
[ "$final_build_state" = "ready" ] || { printf 'WEB-038: prerender state is %s, expected ready\n' "$final_build_state" >&2; exit 1; }
printf 'phase=second-full-process-restart\nbuild_id=%s\nworkflow_id=%s\nworkflow_count=%s\nworkflow_identity_count=%s\nwebsite_state=%s\n' \
	"$recovery_build_id" "$final_workflow_id" "$final_workflow_count" "$final_identity_count" "$final_build_state" \
	>"$evidence_dir/website-build-recovery-final.txt"
printf '%s\n' "$product_pid" >"$evidence_dir/website-build-recovery-server.pid"
preserve_product=1
printf 'WEB-038 PASS: build %s recovered through two full-profile process restarts with one workflow\n' "$recovery_build_id"
