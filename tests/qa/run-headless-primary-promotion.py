#!/usr/bin/env python3
"""Exercise CDN against a fenced, replayed PostgreSQL standby on hosted QA only."""
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import subprocess
import time

ROOT = Path(__file__).resolve().parents[2]
LABEL = "io.zubrium.cdn.promotion-qa"
IMAGE = "postgres:16-alpine"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def main():
    run = os.environ.get("GITHUB_RUN_ID", "") + "-" + os.environ.get("GITHUB_RUN_ATTEMPT", "")
    require(os.environ.get("GITHUB_ACTIONS") == "true" and
            os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted" and
            os.environ.get("RUNNER_OS") == "Linux" and re.fullmatch(r"[0-9]+-[0-9]+", run),
            "requires a hosted GitHub Linux run")
    require(Path(os.environ["GITHUB_WORKSPACE"]).resolve() == ROOT, "checkout mismatch")
    root = Path(os.environ["RUNNER_TEMP"]).resolve() / ("zubrium-cdn-failover-" + run)
    evidence = ROOT / "output" / ("headless-promotion-" + run)
    primary, standby, network = ("zubrium-qa-promotion-" + run + suffix for suffix in ("-primary", "-standby", "-net"))
    db = "zubrium_qa_" + run.replace("-", "_") + "_failover"
    require(not root.exists() and not root.is_symlink() and not evidence.exists(), "paths already exist")
    for kind, name in (("container", primary), ("container", standby), ("network", network)):
        require(subprocess.run(["docker", kind, "inspect", name], capture_output=True).returncode != 0,
                "resource already exists: " + name)
    for port in (15432, 15433):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", port))
    atlas = Path(os.environ["TEST_ATLAS_BINARY"]).resolve()
    require(atlas.is_file(), "Atlas missing")
    password, runtime_password = secrets.token_hex(24), secrets.token_hex(24)
    hidden = [password, runtime_password]

    def command(args, *, data=None, env=None, timeout=300, check=True):
        p = subprocess.run(args, input=data, text=True, capture_output=True, env=env, timeout=timeout)
        if check and p.returncode:
            msg = p.stderr[-2500:] + p.stdout[-2500:]
            for value in hidden:
                msg = msg.replace(value, "[redacted]")
            raise RuntimeError(args[0] + " failed: " + msg)
        return p

    def docker(*args, **kw):
        return command(["docker", *args], **kw)

    def exists(kind, name):
        return docker(kind, "inspect", name, check=False).returncode == 0

    before = docker("image", "inspect", "--format", "{{.Id}}", IMAGE, check=False)
    sha = command(["git", "rev-parse", "HEAD"]).stdout.strip()
    evidence.mkdir(parents=True, mode=0o700)
    (evidence / "manifest.txt").write_text(
        f"run={run}\ncheckout={ROOT}\nsha={sha}\nroot={root}\n"
        f"containers={primary},{standby}\nnetwork={network}\n"
        f"database={db}\nports=127.0.0.1:15432,127.0.0.1:15433\n"
        f"image={IMAGE}\npreexisting_image={before.stdout.strip() if before.returncode == 0 else 'absent'}\n"
        "volumes=none; data on container tmpfs\ncredentials=random, process environment only\n")
    root.mkdir(mode=0o700)
    (root / ".run").write_text(run)
    process = None
    created = []
    pulled = None
    cleanup_errors = []
    try:
        if before.returncode:
            docker("pull", IMAGE, timeout=600)
            pulled = docker("image", "inspect", "--format", "{{.Id}}", IMAGE).stdout.strip()
        docker("network", "create", "--label", LABEL + "=" + run, network)
        created.append(("network", network))
        env = {**os.environ, "POSTGRES_PASSWORD": password, "POSTGRES_DB": db}
        docker("run", "-d", "--pull=never", "--name", primary, "--label", LABEL + "=" + run,
               "--network", network, "--network-alias", "primary", "--tmpfs", "/var/lib/postgresql/data",
               "-p", "127.0.0.1:15432:5432", "-e", "POSTGRES_PASSWORD", "-e", "POSTGRES_DB", IMAGE, env=env)
        created.append(("container", primary))
        for _ in range(90):
            if docker("exec", primary, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", db, check=False).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError("primary did not start")
        sql = ("CREATE ROLE zubrium_core_runtime NOLOGIN;\n"
               f"CREATE ROLE qa_runtime LOGIN PASSWORD '{runtime_password}';\n"
               "GRANT zubrium_core_runtime TO qa_runtime;\n")
        docker("exec", "-i", primary, "psql", "-U", "postgres", "-d", db, "-v", "ON_ERROR_STOP=1", data=sql)
        docker("exec", primary, "sh", "-c",
               'echo "host replication postgres 0.0.0.0/0 scram-sha-256" >> "$PGDATA/pg_hba.conf"; '
               'su-exec postgres pg_ctl reload -D "$PGDATA" >/dev/null')
        docker("run", "-d", "--pull=never", "--name", standby, "--label", LABEL + "=" + run,
               "--network", network, "--tmpfs", "/var/lib/postgresql/data", "-p", "127.0.0.1:15433:5432",
               "-e", "PGPASSWORD", "--entrypoint", "sh", IMAGE, "-c",
                "set -e; chown postgres:postgres /var/lib/postgresql/data; chmod 700 /var/lib/postgresql/data; "
               "su-exec postgres pg_basebackup -h primary -U postgres -D /var/lib/postgresql/data -R -X stream; "
               "exec su-exec postgres postgres -D /var/lib/postgresql/data", env={**os.environ, "PGPASSWORD": password})
        created.append(("container", standby))
        for kind, name in created:
            info = json.loads(docker(kind, "inspect", name).stdout)[0]
            labels = info["Config"]["Labels"] if kind == "container" else info["Labels"]
            require((labels or {}).get(LABEL) == run, "ownership mismatch")
            if kind == "container":
                require(not any(m["Type"] == "volume" for m in info.get("Mounts", [])), "unexpected volume")
        for _ in range(90):
            if docker("exec", standby, "pg_isready", "-h", "127.0.0.1", "-U", "postgres", "-d", db, check=False).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError("standby did not start")
        env = {**os.environ, "GOTOOLCHAIN": "local", "GOBIN": str(root),
               "TEST_CRICO_BINARY": str(root / "crico"), "TEST_CONFIGURATION_ATLAS": str(atlas),
               "TEST_CONFIGURATION_FAILOVER_RUN_ID": run, "TEST_CONFIGURATION_FAILOVER_ROOT": str(root),
               "QA_DB_URL": f"postgres://qa_runtime:{runtime_password}@127.0.0.1:15432/{db}?sslmode=disable",
               "TEST_CONFIGURATION_PROMOTED_URL": f"postgres://qa_runtime:{runtime_password}@127.0.0.1:15433/{db}?sslmode=disable",
               "QA_MIGRATION_URL": f"postgres://postgres:{password}@127.0.0.1:15432/{db}?sslmode=disable"}
        command(["go", "install", "github.com/Zubrium/crico/cli/presentation/crico@v0.1.2"], env={**env, "GOWORK": "off"}, timeout=600)
        overlay = root / "overlay.json"
        overlay.write_text(command(["python3", "tests/go-overlay.py"], env=env).stdout)
        with (root / "test.log").open("w") as log:
            process = subprocess.Popen(["go", "test", "-count=1", "-timeout=12m", "-v",
                "-tags=full,configuration_acceptance", "-overlay=" + str(overlay),
                "./internal/composition", "-run", "^TestConfigurationCDNHeadless$"],
                cwd=ROOT / "main", env=env, stdout=log, stderr=subprocess.STDOUT, start_new_session=True)
            deadline = time.monotonic() + 480
            while not (root / "ready").exists():
                require(process.poll() is None, "CDN exited before promotion")
                require(time.monotonic() < deadline, "CDN readiness timed out")
                time.sleep(1)
            lsn = docker("exec", primary, "psql", "-U", "postgres", "-d", db, "-Atc",
                         "SELECT pg_current_wal_lsn()").stdout.strip()
            require(re.fullmatch(r"[0-9A-F]+/[0-9A-F]+", lsn), "invalid WAL position")
            for _ in range(60):
                replay = docker("exec", standby, "psql", "-U", "postgres", "-d", db, "-Atc",
                    f"SELECT pg_last_wal_replay_lsn() >= '{lsn}'::pg_lsn", check=False)
                if replay.returncode == 0 and replay.stdout.strip() == "t":
                    break
                time.sleep(1)
            else:
                raise RuntimeError("standby did not replay acknowledged WAL")
            fenced_at = time.time_ns()
            docker("stop", "-t", "0", primary)
            docker("exec", standby, "su-exec", "postgres", "pg_ctl", "promote", "-D",
                   "/var/lib/postgresql/data", "-w")
            (root / "promoted").write_text(str(fenced_at))
            result = process.wait(timeout=240)
            log.flush()
            output = (root / "test.log").read_text()
            for value in hidden:
                output = output.replace(value, "[redacted]")
            (evidence / "results.txt").write_text(output)
            require(result == 0 and "HEADLESS_PRIMARY_PROMOTION result=PASS" in output, "promotion acceptance failed")
        print("Headless primary promotion PASS")
    finally:
        if process is not None and process.poll() is None:
            os.killpg(process.pid, signal.SIGTERM)
            try:
                process.wait(timeout=15)
            except subprocess.TimeoutExpired:
                os.killpg(process.pid, signal.SIGKILL)
                process.wait()
        # Preserve bounded diagnostics even if startup or the controller failed.
        log_path = root / "test.log"
        if log_path.is_file():
            output = log_path.read_text()[-200000:]
            for value in hidden:
                output = output.replace(value, "[redacted]")
            (evidence / "results.txt").write_text(output)
        for kind, name in reversed(created):
            if not exists(kind, name):
                continue
            info = json.loads(docker(kind, "inspect", name).stdout)[0]
            labels = info["Config"]["Labels"] if kind == "container" else info["Labels"]
            if (labels or {}).get(LABEL) != run:
                cleanup_errors.append("ownership changed: " + name)
            elif kind == "container":
                docker("rm", "-f", name)
            else:
                docker("network", "rm", name)
        if pulled:
            current = docker("image", "inspect", "--format", "{{.Id}}", IMAGE, check=False)
            if current.returncode == 0 and current.stdout.strip() == pulled:
                docker("image", "rm", IMAGE)
            else:
                cleanup_errors.append("image identity changed")
        if (root / ".run").read_text() == run:
            shutil.rmtree(root)
        else:
            cleanup_errors.append("root ownership changed")
        for kind, name in (("container", primary), ("container", standby), ("network", network)):
            require(not exists(kind, name), "resource remains: " + name)
        for port in (15432, 15433):
            # A recently closed client connection may remain in TIME_WAIT.
            # Verify that a listener can be created without treating it as a leak.
            with socket.socket() as sock:
                sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                sock.bind(("127.0.0.1", port))
                sock.listen(1)
        (evidence / "cleanup.txt").write_text("containers, network and root absent; ports available\n" + "\n".join(cleanup_errors))
        require(not cleanup_errors, "cleanup ownership check failed")


if __name__ == "__main__":
    main()
