#!/usr/bin/env python3
"""Run the CDN shard-loss scenario on a newly created GitHub-hosted PostgreSQL."""
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import time

ROOT = Path(__file__).resolve().parents[2]
LABEL = "io.zubrium.shard-qa.run"
IMAGE = "postgres:16-alpine"
PORT = 15432


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def main():
    run = os.environ.get("GITHUB_RUN_ID", "") + "-" + os.environ.get("GITHUB_RUN_ATTEMPT", "")
    require(os.environ.get("GITHUB_ACTIONS") == "true" and
            os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted" and
            os.environ.get("RUNNER_OS") == "Linux" and re.fullmatch(r"[0-9]+-[0-9]+", run),
            "requires a GitHub-hosted Linux run")
    require(Path(os.environ["GITHUB_WORKSPACE"]).resolve() == ROOT, "checkout mismatch")
    root = Path(os.environ["RUNNER_TEMP"]).resolve() / ("zubrium-shard-qa-" + run)
    evidence = ROOT / "output" / ("shard-recovery-" + run)
    name = "zubrium-qa-shard-" + run
    require(not root.exists() and not root.is_symlink() and not evidence.exists(), "run paths already exist")
    atlas = Path(os.environ["TEST_ATLAS_BINARY"]).resolve()
    require(atlas.is_file(), "Atlas binary missing")
    password, runtime_password = secrets.token_hex(24), secrets.token_hex(24)
    secrets_to_hide = [password, runtime_password]

    def command(args, *, data=None, env=None, check=True, timeout=300):
        result = subprocess.run(args, input=data, text=True, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, env=env, timeout=timeout)
        if check and result.returncode:
            detail = result.stdout[-3000:]
            for secret in secrets_to_hide:
                detail = detail.replace(secret, "[redacted]")
            raise RuntimeError(f"{args[0]} failed ({result.returncode}): {detail}")
        return result

    def docker(*args, **kwargs):
        return command(["docker", *args], **kwargs)

    def exists(kind, item):
        return docker(kind, "inspect", item, check=False).returncode == 0

    require(not exists("container", name) and not exists("network", name), "Docker names already exist")
    image_before = docker("image", "inspect", "--format", "{{.Id}}", IMAGE, check=False)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", PORT))
    sha = command(["git", "rev-parse", "HEAD"]).stdout.strip()
    evidence.mkdir(parents=True, mode=0o700)
    manifest = [
        f"run={run}", f"checkout={ROOT}", f"sha={sha}", f"root={root}",
        f"container={name}", f"network={name}", f"image={IMAGE}",
        f"preexisting_image={image_before.stdout.strip() if image_before.returncode == 0 else 'absent'}",
        f"databases=zubrium_qa_{run}_shard_system,zubrium_qa_{run}_shard_secondary",
        f"port=127.0.0.1:{PORT}", "volume=none; PostgreSQL data is tmpfs",
        f"proxy=127.0.0.1:ephemeral inside test; temporary files under {root}",
        f"atlas={atlas}", "credentials=random, process environment only",
    ]
    (evidence / "manifest.txt").write_text("\n".join(manifest) + "\n")
    root.mkdir(mode=0o700)
    (root / ".run").write_text(run)
    (root / "tmp").mkdir(mode=0o700)
    network_created = container_created = False
    pulled_id = None
    cleanup_errors = []
    try:
        if image_before.returncode:
            docker("pull", IMAGE, timeout=600)
            pulled_id = docker("image", "inspect", "--format", "{{.Id}}", IMAGE).stdout.strip()
        docker("network", "create", "--label", f"{LABEL}={run}", name)
        network_created = True
        docker("run", "--detach", "--pull=never", "--name", name, "--label", f"{LABEL}={run}",
               "--network", name, "--tmpfs", "/var/lib/postgresql/data",
               "--publish", f"127.0.0.1:{PORT}:5432",
               "--env", "POSTGRES_USER", "--env", "POSTGRES_PASSWORD", IMAGE,
               env={**os.environ, "POSTGRES_USER": "qa", "POSTGRES_PASSWORD": password})
        container_created = True
        info = json.loads(docker("container", "inspect", name).stdout)[0]
        require(info["Config"]["Labels"].get(LABEL) == run and
                not any(m["Type"] == "volume" for m in info.get("Mounts", [])), "unexpected container ownership or volume")
        for _ in range(90):
            if docker("exec", name, "pg_isready", "-h", "127.0.0.1", "-U", "qa", check=False).returncode == 0:
                break
            time.sleep(2)
        else:
            raise RuntimeError("PostgreSQL did not start")
        databases = [f"zubrium_qa_{run}_shard_{part}" for part in ("system", "secondary")]
        sql = ("CREATE ROLE zubrium_core_runtime NOLOGIN;\n"
               f"CREATE ROLE qa_runtime LOGIN PASSWORD '{runtime_password}';\n"
               "GRANT zubrium_core_runtime TO qa_runtime;\n" +
               "".join(f'CREATE DATABASE "{db}";\n' for db in databases))
        docker("exec", "-i", name, "psql", "-U", "qa", "-d", "postgres", "-v", "ON_ERROR_STOP=1", data=sql)
        env = {**os.environ, "TMPDIR": str(root / "tmp"), "QA_SHARD_RUN_ID": run,
               "TEST_ATLAS_BINARY": str(atlas)}
        init = root / "core-db-init"
        command(["go", "build", "-o", str(init), "github.com/Zubrium/core/v3/cmd/core-db-init"], env=env, timeout=600)
        for part, db in zip(("SYSTEM", "SECONDARY"), databases):
            runtime = f"postgres://qa_runtime:{runtime_password}@127.0.0.1:{PORT}/{db}?sslmode=disable"
            migration = f"postgres://qa:{password}@127.0.0.1:{PORT}/{db}?sslmode=disable"
            env[f"QA_SHARD_{part}_DSN"] = runtime
            env[f"QA_SHARD_{part}_MIGRATION_DSN"] = migration
            init_env = {**env, "QA_INIT_ENDPOINT": json.dumps({"type": "postgres", "url": migration})}
            command([str(init), "-destination-env", "QA_INIT_ENDPOINT", "-atlas", str(atlas),
                     "-timeout", "60s", "-confirm-new-offline"], env=init_env)
        overlay = root / "overlay.json"
        overlay.write_text(command(["python3", "tests/go-overlay.py"], env=env).stdout)
        # Run from main to preserve the workspace's package boundary.
        result = subprocess.run(["go", "test", "-count=1", "-timeout=3m", "-v",
                                 "-overlay=" + str(overlay), "-tags=cdn_shard_recovery_acceptance",
                                 "./cmd/zubrium", "-run", "^TestCDNShardLossAndRecovery$"],
                                cwd=ROOT / "main", env=env, text=True, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, timeout=300)
        output = result.stdout
        for secret in secrets_to_hide:
            output = output.replace(secret, "[redacted]")
        (evidence / "results.txt").write_text(output)
        require(result.returncode == 0, "CDN shard recovery test failed; inspect results.txt")
    finally:
        if container_created:
            info = json.loads(docker("container", "inspect", name).stdout)[0]
            if info["Config"]["Labels"].get(LABEL) == run:
                docker("container", "rm", "--force", name)
            else:
                cleanup_errors.append("container ownership changed")
        if network_created:
            info = json.loads(docker("network", "inspect", name).stdout)[0]
            if (info.get("Labels") or {}).get(LABEL) == run:
                docker("network", "rm", name)
            else:
                cleanup_errors.append("network ownership changed")
        if pulled_id:
            current = docker("image", "inspect", "--format", "{{.Id}}", IMAGE, check=False)
            if current.returncode == 0 and current.stdout.strip() == pulled_id:
                docker("image", "rm", IMAGE)
            else:
                cleanup_errors.append("image identity changed")
        if (root / ".run").read_text() == run:
            shutil.rmtree(root)
        else:
            cleanup_errors.append("root ownership changed")
        require(not exists("container", name) and not exists("network", name) and not root.exists(),
                "run-owned resources remain")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", PORT))
        (evidence / "cleanup.txt").write_text("container, network, root absent; port free\n" + "\n".join(cleanup_errors))
        require(not cleanup_errors, "cleanup ownership check failed")


if __name__ == "__main__":
    main()
