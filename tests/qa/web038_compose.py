"""WEB-038 crash recovery against the current run's isolated Compose project."""
from hashlib import sha256
from http.client import HTTPConnection
import re
import subprocess
import time


UUID = re.compile(r"[0-9a-f]{8}-[0-9a-f]{4}-[1-8][0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\Z")


def run_web038(runner, state, state_file):
    """Inject a lost Coordinator acknowledgement, then gate startup recovery."""
    if not re.fullmatch(r"r255-compose-[0-9]+-[0-9]+", runner.run_id):
        raise ValueError("invalid run identity")
    route = state["routes"][0]["id"]
    if not UUID.fullmatch(route) or not UUID.fullmatch(state["snapshotID"]):
        raise ValueError("invalid run-owned fixture identity")
    project = runner.project
    context = runner.context
    if not project.startswith("website-obs-r255-") or not context.startswith("website-qa-r255-"):
        raise ValueError("invalid disposable Compose identity")

    def container(service):
        cid = runner.compose("ps", "--all", "--quiet", service).stdout.strip()
        if not re.fullmatch(r"[0-9a-f]{64}", cid):
            raise ValueError("missing exact run-owned container")
        label = runner.command(["docker", "--context", context, "inspect", "--format",
                                '{{index .Config.Labels "com.docker.compose.project"}}', cid]).stdout.strip()
        if label != project:
            raise ValueError("container does not belong to this Compose project")
        return cid

    postgres = container("obs-postgres")
    product = container("zubrium-obs")
    def psql_args():
        return ["docker", "--context", context, "exec", "-i", postgres,
                "psql", "-X", "-qAt", "-v", "ON_ERROR_STOP=1", "-U", "obs_admin", "-d", "zubrium_obs"]
    def sql(query):
        return runner.command(psql_args() + ["-c", query]).stdout.strip()
    def wait_for(check, seconds, description):
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            value = check()
            if value:
                return value
            time.sleep(.5)
        raise RuntimeError(f"WEB-038 timed out: {description}")
    def ready():
        connection = HTTPConnection("127.0.0.1", 18080, timeout=2)
        try:
            connection.request("GET", "/readyz")
            response = connection.getresponse()
            response.read()
            return response.status
        except OSError:
            return None
        finally:
            connection.close()

    schema = "qa_" + runner.run_id.replace("-", "_")
    trigger = "website_build_receipt_" + runner.run_id.replace("-", "_")
    if len(schema) > 63 or len(trigger) > 63:
        raise ValueError("run-specific SQL identifier exceeds PostgreSQL limit")
    started = sql("SELECT clock_timestamp()::text")
    if not re.fullmatch(r"[0-9 :.+-]+", started):
        raise ValueError("unexpected database timestamp")
    sql(f"""DO $$ BEGIN
      IF EXISTS (SELECT 1 FROM pg_namespace WHERE nspname='{schema}') THEN
        RAISE EXCEPTION 'WEB-038 schema already exists'; END IF;
    END $$;
    CREATE SCHEMA {schema} AUTHORIZATION obs_admin;
    CREATE TABLE {schema}.recovery_gate (hold_updates boolean NOT NULL);
    INSERT INTO {schema}.recovery_gate VALUES (true);
    CREATE FUNCTION {schema}.hold_build_receipt() RETURNS trigger
    LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog,{schema} AS $$
    BEGIN
      IF NEW.engine_id='website' AND NEW.namespace='website/builds'
        AND NEW.scope_type='job' AND NEW.scope_id='build'
        AND NEW.index_data->>'record_type'='build' AND NEW.index_data->>'state'='resolving'
        AND (SELECT hold_updates FROM {schema}.recovery_gate LIMIT 1) THEN
        PERFORM pg_catalog.pg_sleep(300);
      END IF;
      RETURN NEW;
    END $$;
    CREATE TRIGGER {trigger} BEFORE UPDATE ON data.records
      FOR EACH ROW EXECUTE FUNCTION {schema}.hold_build_receipt();""")
    request = None
    lock = None
    gate_removed = False
    try:
        request = subprocess.Popen(["node", "setup.mjs", "build-recovery-start"],
                                   cwd=runner.e2e_dir, env=runner.env,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        sleeping = wait_for(lambda: sql("SELECT pid FROM pg_stat_activity WHERE datname=current_database() "
                            "AND state='active' AND wait_event='PgSleep' "
                            "AND query ILIKE 'UPDATE data.records%' LIMIT 1"), 120, "lost acknowledgement gate")
        if not sleeping.isdigit() or request.poll() is not None:
            raise RuntimeError("WEB-038 request did not reach the gate")
        # Kill only the container whose Compose project label was verified above.
        if container("zubrium-obs") != product:
            raise RuntimeError("product container changed before crash")
        runner.command(["docker", "--context", context, "kill", "--signal", "KILL", product])
        if request.wait(timeout=30) == 0:
            raise RuntimeError("WEB-038 request unexpectedly received the acknowledgement")
        sql(f"SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE pid={sleeping} "
            "AND datname=current_database() AND wait_event='PgSleep'")
        wait_for(lambda: sql(f"SELECT count(*)=0 FROM pg_stat_activity WHERE pid={sleeping}") == "t",
                 30, "crashed database connection release")
        build = sql(f"SELECT payload->>'id' FROM data.records WHERE engine_id='website' "
                    "AND namespace='website/builds' AND scope_type='job' AND scope_id='build' "
                    "AND index_data->>'record_type'='build' AND index_data->>'state'='queued' "
                    f"AND payload->'trusted_input'->>'route_id'='{route}' "
                    f"AND created_at >= TIMESTAMPTZ '{started}' ORDER BY created_at DESC LIMIT 1")
        if not UUID.fullmatch(build):
            raise RuntimeError("WEB-038 queued build missing after crash")
        key = sha256(b"engine.website\0build/" + build.encode("ascii")).hexdigest()
        workflow = sql("SELECT workflow_id::text FROM coordination.workflows "
                       f"WHERE owner_class_id='engine.website' AND idempotency_key='{key}'")
        if not UUID.fullmatch(workflow):
            raise RuntimeError("WEB-038 durable workflow missing or duplicated")
        sql(f"DROP TRIGGER {trigger} ON data.records; DROP SCHEMA {schema} CASCADE")
        gate_removed = True
        lock = subprocess.Popen(psql_args(), stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, text=True, bufsize=1, env=runner.env)
        lock.stdin.write("BEGIN;\n" + f"SELECT record_key FROM data.records WHERE engine_id='website' "
                         "AND namespace='website/builds' AND scope_type='job' AND scope_id='build' "
                         f"AND record_key='build/{build}' FOR UPDATE;\n\\echo WEB038_ROW_LOCK_ACQUIRED\n")
        lock.stdin.flush()
        # Observe the lock through PostgreSQL rather than relying on pipe buffering.
        def lock_acquired():
            if lock.poll() is not None:
                raise RuntimeError("WEB-038 row-lock client exited: " + lock.stdout.read()[-500:])
            return sql("SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() "
                       "AND state='idle in transaction' AND query ILIKE '%FOR UPDATE%'::text") == "1"
        wait_for(lock_acquired, 20, "recovery row lock")
        runner.compose("start", "zubrium-obs")
        lock_observed = wait_for(lambda: sql("SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() "
                                             "AND wait_event_type='Lock' AND query ILIKE 'UPDATE data.records SET payload=%'") != "0",
                                 60, "startup recovery lock")
        if not lock_observed or ready() == 204:
            raise RuntimeError("WEB-038 readiness opened before recovery")
        lock.stdin.write("COMMIT;\n\\q\n")
        lock.stdin.flush()
        lock.communicate(timeout=20)
        if lock.returncode != 0:
            raise RuntimeError("WEB-038 row lock release failed")
        lock = None
        runner.wait_http("/readyz", timeout=240)
        env = {**runner.env, "E2E_STATE_FILE": str(state_file), "E2E_BUILD_RECOVERY_ID": build}
        runner.command(["node", "setup.mjs", "build-recovery-assert"], cwd=runner.e2e_dir,
                       env=env, timeout=300, evidence_name="web038-assert.txt")
        if container("zubrium-obs") != product:
            raise RuntimeError("WEB-038 product identity changed before second restart")
        runner.command(["docker", "--context", context, "restart", product])
        runner.wait_http("/readyz", timeout=240)
        runner.command(["node", "setup.mjs", "build-recovery-assert"], cwd=runner.e2e_dir,
                       env=env, timeout=300, evidence_name="web038-restart-assert.txt")
        runner.record("web038-result.txt", "scenario=WEB-038\ninput=lost Coordinator acknowledgement followed by two process restarts\n"
                      "expected=readiness gated, durable build completes and idempotent replay retains identity\n"
                      "actual=trigger observed, one workflow retained, startup lock observed, replay and restart passed\n"
                      "result=PASS\ndenominator=1/1\n")
    finally:
        if request is not None and request.poll() is None:
            request.terminate()
            request.wait(timeout=10)
        if lock is not None and lock.poll() is None:
            lock.stdin.close()
            lock.wait(timeout=20)
        if not gate_removed:
            sql(f"DROP TRIGGER IF EXISTS {trigger} ON data.records; DROP SCHEMA IF EXISTS {schema} CASCADE")
