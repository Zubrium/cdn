#!/usr/bin/env python3
"""Provision run-owned persistence services for headless CDN acceptance.

Only GitHub-hosted Linux runners are supported. Credentials never enter evidence.
"""
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import time
import urllib.request


ROOT = Path(__file__).resolve().parents[2]
DATABASES = ("postgres", "sqlite", "mariadb")
OBJECTS = ("fs", "s3")
PORTS = (15432, 13306, 19000, 19001)
LABEL = "io.zubrium.persistence-qa.run"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Matrix:
    def __init__(self):
        run, attempt = os.environ.get("GITHUB_RUN_ID", ""), os.environ.get("GITHUB_RUN_ATTEMPT", "")
        require(os.environ.get("GITHUB_ACTIONS") == "true" and
                os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted" and
                os.environ.get("RUNNER_OS") == "Linux" and run.isdigit() and attempt.isdigit(),
                "requires a GitHub-hosted Linux runner")
        require(Path(os.environ["GITHUB_WORKSPACE"]).resolve() == ROOT, "checkout mismatch")
        self.run = f"{run}-{attempt}"
        self.temp = Path(os.environ["RUNNER_TEMP"]).resolve()
        require(self.temp.is_dir(), "runner temp missing")
        self.root = self.temp / f"zubrium-cdn-persistence-{self.run}"
        self.evidence = ROOT / "output" / f"persistence-{self.run}"
        self.network = f"zubrium-qa-{self.run}"
        self.containers = {kind: f"{self.network}-{kind}" for kind in ("postgres", "mariadb")}
        self.images = ("postgres:16-alpine", "mariadb:11.4")
        self.image_before = {}
        self.owned_images = {}
        self.databases = {f"{db}-{obj}": f"zubrium_qa_{run}_{attempt}_{db}_{obj}"
                          for db in ("postgres", "mariadb") for obj in OBJECTS}
        require(all(len(name) <= 63 for name in self.databases.values()), "database name too long")
        self.bucket = f"zubrium-core-qa-{self.run}"
        self.env = os.environ.copy()
        self.passwords = {key: secrets.token_hex(24) for key in ("pg", "maria", "runtime", "migration", "minio", "bootstrap")}
        self.redactions = set(self.passwords.values())
        self.identity = f"persistence-qa-{self.run}"
        self.minio_process = None
        self.created_root = False
        self.results = []
        self.cleanup_errors = []
        self.init = self.temp / "zubrium-qa-db-init"
        self.atlas = self.temp / "zubrium-qa-atlas"
        self.minio = self.temp / "zubrium-qa-minio"

    def command(self, args, *, env=None, data=None, check=True, timeout=180, cwd=None):
        result = subprocess.run(args, input=data, text=True, stdout=subprocess.PIPE,
                                stderr=subprocess.STDOUT, env=env or self.env, timeout=timeout, cwd=cwd)
        if check and result.returncode:
            detail = self.redact(result.stdout[-2000:])
            raise RuntimeError(f"{args[0]} {args[1] if len(args) > 1 else ''} failed (exit {result.returncode}): {detail}")
        return result

    def redact(self, text):
        for secret in sorted(self.redactions, key=len, reverse=True):
            text = text.replace(secret, "[redacted]")
        return text

    def docker(self, *args, **kwargs):
        return self.command(["docker", *args], **kwargs)

    def preflight(self):
        require(not self.root.exists() and not self.root.is_symlink() and not self.evidence.exists(), "QA paths already exist")
        require(all(p.is_file() for p in (self.init, self.atlas, self.minio)), "QA binaries missing")
        self.command(["aws", "--version"])
        for port in PORTS:
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", port))
        for name in self.containers.values():
            require(self.docker("container", "inspect", name, check=False).returncode != 0, "container name already exists")
        require(self.docker("network", "inspect", self.network, check=False).returncode != 0, "network name already exists")
        for image in self.images:
            found = self.docker("image", "inspect", "--format", "{{.Id}}", image, check=False)
            self.image_before[image] = found.stdout.strip() if found.returncode == 0 else None
        self.evidence.mkdir(parents=True, mode=0o700)
        manifest = [f"run={self.run}", f"checkout={ROOT}", f"sha={self.command(['git', 'rev-parse', 'HEAD']).stdout.strip()}",
                    f"root={self.root}", f"network={self.network}", f"bucket={self.bucket}",
                    "ports=" + ",".join(map(str, PORTS)), "volumes=none; database and object data use tmpfs",
                    "images=" + ",".join(self.images), "existing_image_ids=" + json.dumps(self.image_before, sort_keys=True),
                    f"minio_binary={self.minio}; release=2025-09-07T16-13-09Z; sha256=7c5bd8512c6e966455b1d198209358b2d191c77a83ab377c4073281065fb855f",
                    "containers=" + ",".join(self.containers.values()),
                    "databases=" + ",".join(self.databases.values()),
                    "sqlite_and_fs=" + str(self.root / '{sqlite,postgres,mariadb}-{fs,s3}'),
                    "credentials=random and private; service identity files inside root only"]
        (self.evidence / "manifest.txt").write_text("\n".join(manifest) + "\n")
        self.root.mkdir(mode=0o700)
        self.created_root = True
        (self.root / ".run").write_text(self.run)

    def start_services(self):
        for image in self.images:
            if self.image_before[image] is None:
                try:
                    self.docker("pull", image, timeout=600)
                finally:
                    found = self.docker("image", "inspect", "--format", "{{.Id}}", image, check=False)
                    if found.returncode == 0:
                        self.owned_images[image] = found.stdout.strip()
        self.docker("network", "create", "--label", f"{LABEL}={self.run}", self.network)
        specs = {
            "postgres": ("postgres:16-alpine", "5432", "/var/lib/postgresql/data", {"POSTGRES_USER": "qa", "POSTGRES_PASSWORD": self.passwords["pg"]}, []),
            "mariadb": ("mariadb:11.4", "3306", "/var/lib/mysql", {"MARIADB_ROOT_PASSWORD": self.passwords["maria"]}, []),
        }
        for (kind, (image, internal, tmpfs, values, tail)), port in zip(specs.items(), PORTS[:2]):
            env = {**self.env, **values}
            args = ["run", "--detach", "--pull=never", "--name", self.containers[kind], "--label", f"{LABEL}={self.run}",
                    "--network", self.network, "--tmpfs", tmpfs, "--publish", f"127.0.0.1:{port}:{internal}"]
            for key in values:
                args += ["--env", key]
            self.docker(*args, image, *tail, env=env, timeout=600)
            info = json.loads(self.docker("container", "inspect", self.containers[kind]).stdout)[0]
            require(not any(mount["Type"] == "volume" for mount in info.get("Mounts", [])), "unexpected Docker volume")
        minio_user = "qa" + self.run.replace("-", "")
        minio_env = {**self.env, "MINIO_ROOT_USER": minio_user, "MINIO_ROOT_PASSWORD": self.passwords["minio"], "MINIO_BROWSER": "off"}
        minio_data = self.root / "minio-data"
        minio_data.mkdir(mode=0o700)
        with (self.root / "minio.log").open("w") as log:
            self.minio_process = subprocess.Popen([str(self.minio), "server", str(minio_data), "--address", "127.0.0.1:19000", "--console-address", "127.0.0.1:19001"], env=minio_env, stdout=log, stderr=subprocess.STDOUT)
        for _ in range(90):
            pg = self.docker("exec", self.containers["postgres"], "pg_isready", "-h", "127.0.0.1", "-U", "qa", "-d", "postgres", check=False)
            # ping can return success even when authentication fails. Wait for
            # the final TCP server and an authenticated query instead.
            maria = self.docker("exec", self.containers["mariadb"], "sh", "-c", 'mariadb --protocol=tcp -h127.0.0.1 -uroot -p"$MARIADB_ROOT_PASSWORD" -e "SELECT 1"', check=False)
            try:
                require(self.minio_process.poll() is None, "MinIO exited during startup: " + self.redact((self.root / "minio.log").read_text()[-1500:]))
                with urllib.request.urlopen("http://127.0.0.1:19000/minio/health/ready", timeout=2) as response:
                    minio = response.status == 200
            except OSError:
                minio = False
            if pg.returncode == 0 and maria.returncode == 0 and minio:
                break
            time.sleep(2)
        else:
            raise RuntimeError("disposable services did not become ready")
        self.pg("CREATE ROLE zubrium_core_runtime NOLOGIN;\n" +
                f"CREATE ROLE qa_runtime LOGIN PASSWORD '{self.passwords['runtime']}';\nGRANT zubrium_core_runtime TO qa_runtime;\n")
        self.maria("".join(f"CREATE USER 'qa_runtime_{obj}'@'%' IDENTIFIED BY '{self.passwords['runtime']}';\n" for obj in OBJECTS) +
                   f"CREATE USER 'qa_migration'@'%' IDENTIFIED BY '{self.passwords['migration']}';\n" +
                   "".join(f"CREATE DATABASE `{name}` CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;\nGRANT ALL ON `{name}`.* TO 'qa_migration'@'%';\n"
                           for key, name in self.databases.items() if key.startswith("mariadb-")))
        self.pg("".join(f'CREATE DATABASE "{name}";\n' for key, name in self.databases.items() if key.startswith("postgres-")))
        self.env.update({"AWS_ACCESS_KEY_ID": minio_user, "AWS_SECRET_ACCESS_KEY": self.passwords["minio"], "AWS_DEFAULT_REGION": "us-east-1"})
        self.command(["aws", "--endpoint-url", "http://127.0.0.1:19000", "s3api", "create-bucket", "--bucket", self.bucket])

    def pg(self, sql):
        self.docker("exec", "-i", self.containers["postgres"], "psql", "-U", "qa", "-d", "postgres", "-v", "ON_ERROR_STOP=1", data=sql)

    def maria(self, sql):
        return self.docker("exec", "-i", self.containers["mariadb"], "sh", "-c", 'exec mariadb -N -uroot -p"$MARIADB_ROOT_PASSWORD"', data=sql).stdout

    def cleanup(self):
        if self.minio_process is not None:
            self.minio_process.terminate()
            try:
                self.minio_process.wait(timeout=20)
            except subprocess.TimeoutExpired:
                self.minio_process.kill()
                self.minio_process.wait(timeout=10)
            self.minio_process = None
        for name in self.containers.values():
            info = self.docker("container", "inspect", name, check=False)
            if info.returncode == 0:
                obj = json.loads(info.stdout)[0]
                if obj.get("Config", {}).get("Labels", {}).get(LABEL) != self.run:
                    self.cleanup_errors.append("container ownership mismatch")
                    continue
                # No named volumes are passed. Docker removes only anonymous
                # volumes created for this owned container if an image declares one.
                if self.docker("rm", "--force", "--volumes", obj["Id"], check=False).returncode:
                    self.cleanup_errors.append("container removal failed")
        info = self.docker("network", "inspect", self.network, check=False)
        if info.returncode == 0:
            obj = json.loads(info.stdout)[0]
            if obj.get("Labels", {}).get(LABEL) != self.run or self.docker("network", "rm", obj["Id"], check=False).returncode:
                self.cleanup_errors.append("network removal failed or ownership mismatch")
        for image, image_id in self.owned_images.items():
            found = self.docker("image", "inspect", "--format", "{{.Id}}", image, check=False)
            if found.returncode == 0 and found.stdout.strip() != image_id:
                self.cleanup_errors.append("image ownership mismatch")
            elif found.returncode == 0 and self.docker("image", "rm", image, check=False).returncode:
                self.cleanup_errors.append("image removal failed")
            if self.docker("image", "inspect", image, check=False).returncode == 0:
                self.cleanup_errors.append("run-owned image remains")
        if self.created_root:
            if self.root.is_symlink() or (self.root / ".run").read_text() != self.run:
                self.cleanup_errors.append("root ownership mismatch")
            else:
                shutil.rmtree(self.root)
        if any(self.docker("container", "inspect", n, check=False).returncode == 0 for n in self.containers.values()):
            self.cleanup_errors.append("container remains")
        if self.docker("network", "inspect", self.network, check=False).returncode == 0 or self.root.exists():
            self.cleanup_errors.append("network or root remains")
        for port in PORTS:
            with socket.socket() as sock:
                if sock.connect_ex(("127.0.0.1", port)) == 0:
                    self.cleanup_errors.append(f"port {port} still listening")
        (self.evidence / "cleanup.txt").write_text("PASS\n" if not self.cleanup_errors else "FAIL\n" + "\n".join(self.cleanup_errors))
