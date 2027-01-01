#!/usr/bin/env python3
"""Exercise the full CDN binary against six run-owned persistence combinations.

Only GitHub-hosted Linux runners are supported. Credentials never enter evidence.
"""
import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import subprocess
import time
import urllib.error
import urllib.request
import uuid

import yaml

ROOT = Path(__file__).resolve().parents[2]
DATABASES = ("postgres", "sqlite", "mariadb")
OBJECTS = ("fs", "s3")
PORTS = (15432, 13306, 19000, 19001, 18080, 18081)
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
        self.core_databases = {f"{db}-{obj}": f"zubrium_core_qa_{run}_{attempt}_matrix_{db}_{obj}"
                               for db in ("postgres", "mariadb") for obj in OBJECTS}
        require(all(len(name) <= 63 for name in self.databases.values()), "database name too long")
        self.bucket = f"zubrium-core-qa-{self.run}"
        self.env = os.environ.copy()
        self.passwords = {key: secrets.token_hex(24) for key in ("pg", "maria", "runtime", "migration", "minio", "bootstrap")}
        self.redactions = set(self.passwords.values())
        self.identity = f"persistence-qa-{self.run}"
        self.process = None
        self.minio_process = None
        self.created_root = False
        self.results = []
        self.cleanup_errors = []
        self.binary = self.temp / "zubrium-qa-product"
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
        require(all(p.is_file() for p in (self.binary, self.init, self.atlas, self.minio)), "QA binaries missing")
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
                    "core_matrix_databases=" + ",".join(self.core_databases.values()),
                    f"core_test_source={self.root / 'core-source'}; version=CDN pinned module; race detector",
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
                   "".join(f"CREATE USER 'qa_core_runtime_{obj}'@'%' IDENTIFIED BY '{self.passwords['runtime']}';\n" for obj in OBJECTS) +
                   f"CREATE USER 'qa_migration'@'%' IDENTIFIED BY '{self.passwords['migration']}';\n" +
                   "".join(f"CREATE DATABASE `{name}` CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;\nGRANT ALL ON `{name}`.* TO 'qa_migration'@'%';\n"
                           for key, name in self.databases.items() if key.startswith("mariadb-")))
        self.pg("".join(f'CREATE DATABASE "{name}";\n' for key, name in self.databases.items() if key.startswith("postgres-")))
        self.pg("".join(f'CREATE DATABASE "{name}";\n' for key, name in self.core_databases.items() if key.startswith("postgres-")))
        self.maria("".join(f"CREATE DATABASE `{name}` CHARACTER SET utf8mb4 COLLATE utf8mb4_bin;\n"
                           f"GRANT ALL ON `{name}`.* TO 'qa_migration'@'%';\n"
                           for key, name in self.core_databases.items() if key.startswith("mariadb-")))
        self.env.update({"AWS_ACCESS_KEY_ID": minio_user, "AWS_SECRET_ACCESS_KEY": self.passwords["minio"], "AWS_DEFAULT_REGION": "us-east-1"})
        self.command(["aws", "--endpoint-url", "http://127.0.0.1:19000", "s3api", "create-bucket", "--bucket", self.bucket])

    def pg(self, sql):
        self.docker("exec", "-i", self.containers["postgres"], "psql", "-U", "qa", "-d", "postgres", "-v", "ON_ERROR_STOP=1", data=sql)

    def maria(self, sql):
        return self.docker("exec", "-i", self.containers["mariadb"], "sh", "-c", 'exec mariadb -N -uroot -p"$MARIADB_ROOT_PASSWORD"', data=sql).stdout

    def config(self, database, objects):
        key = f"{database}-{objects}"
        directory = self.root / key
        directory.mkdir(mode=0o700)
        (directory / "objects").mkdir(mode=0o700)
        cfg = yaml.safe_load((ROOT / "main/config.example.yaml").read_text())
        core = cfg["core"]
        core.update(database_type=database, primary_mode="local" if database == "sqlite" else "stable", object_store_type=objects, bootstrap_secret_env="ZUBRIUM_BOOTSTRAP_SECRET")
        cfg["http"]["listen_address"] = "127.0.0.1:18080"
        cfg["router_api"]["public_listen_address"] = "127.0.0.1:18081"
        cfg["admin_api"]["allowed_origins"] = ["http://127.0.0.1:18080"]
        # The full product profile includes Shop and its archive worker. Keep
        # even unused integration credentials and staging inside this run's
        # private directory; no GitHub requests are made by this matrix.
        staging = directory / "feature-import"
        staging.mkdir(mode=0o700)
        shop_key = directory / "qa-github-app.pem"
        self.command(["openssl", "genpkey", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048", "-out", str(shop_key)])
        shop_key.chmod(0o400)
        cfg["feature_import"] = {
            "target_file_set_id": str(uuid.uuid4()), "staging_directory": str(staging),
            "service_credential_env": "ZUBRIUM_FEATURE_IMPORT_SERVICE_CREDENTIAL", "output_groups": ["features"],
            "max_archive_bytes": 1048576, "max_entries": 16, "max_entry_bytes": 65536,
            "max_expanded_bytes": 262144, "max_compression_ratio": 100,
        }
        cfg["shop"] = {
            "app_id": 1, "private_key_file": str(shop_key),
            "service_credential_env": "ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL", "output_groups": ["features"],
            "timeout": "30s", "poll_tick": "30s", "max_preview_pages": 1000, "max_import_polls": 120,
            "max_json_bytes": 1048576, "max_manifest_bytes": 1048576, "max_archive_bytes": 67108864,
            "max_release_pages": 10, "max_asset_pages": 10, "max_redirects": 3,
        }
        env = self.env.copy()
        if key == "sqlite-fs":
            cfg["router_api"]["upload_allowed_content_types"].append("video/mp4")
            env["GOMAXPROCS"] = "2"
        env["ZUBRIUM_BOOTSTRAP_SECRET"] = self.passwords["bootstrap"]
        env["ZUBRIUM_BUILD_IDENTITY"] = self.identity
        for key_name in ("ZUBRIUM_ROUTER_SERVICE_CREDENTIAL", "ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL", "ZUBRIUM_CONTENT_SERVICE_CREDENTIAL", "ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL", "ZUBRIUM_FEATURE_IMPORT_SERVICE_CREDENTIAL"):
            env[key_name] = self.passwords["bootstrap"]
        if database == "sqlite":
            for field in ("database_url_env", "migration_database_url_env", "atlas_binary", "migration_lock_timeout", "connect_timeout", "max_lifetime", "max_idle_time", "health_interval"):
                core.pop(field)
            core.update(sqlite_path=str(directory / "core.db"), sqlite_busy_timeout="2s")
        else:
            name = self.databases[key]
            if database == "postgres":
                env["ZUBRIUM_DATABASE_URL"] = f"postgres://qa_runtime:{self.passwords['runtime']}@127.0.0.1:15432/{name}?sslmode=disable"
                env["ZUBRIUM_MIGRATION_DATABASE_URL"] = f"postgres://qa:{self.passwords['pg']}@127.0.0.1:15432/{name}?sslmode=disable"
            else:
                env["ZUBRIUM_DATABASE_URL"] = f"mariadb://qa_runtime_{objects}:{self.passwords['runtime']}@127.0.0.1:13306/{name}"
                env["ZUBRIUM_MIGRATION_DATABASE_URL"] = f"mariadb://qa_migration:{self.passwords['migration']}@127.0.0.1:13306/{name}"
                core.pop("health_interval")
            core["atlas_binary"] = str(self.atlas)
        if objects == "fs":
            for field in list(core):
                if field.startswith("s3_"):
                    del core[field]
            core["fs_directory"] = str(directory / "objects")
        else:
            core.update(s3_endpoint="http://127.0.0.1:19000", s3_bucket=self.bucket)
            env["ZUBRIUM_S3_ACCESS_KEY"] = self.env["AWS_ACCESS_KEY_ID"]
            env["ZUBRIUM_S3_SECRET_KEY"] = self.passwords["minio"]
        config = directory / "config.yaml"
        config.write_text(yaml.safe_dump(cfg))
        config.chmod(0o600)
        if database != "sqlite":
            init_env = {**env, "QA_INIT_ENDPOINT": json.dumps({"type": database, "url": env["ZUBRIUM_MIGRATION_DATABASE_URL"]})}
            self.command([str(self.init), "-destination-env", "QA_INIT_ENDPOINT", "-atlas", str(self.atlas), "-timeout", "60s", "-confirm-new-offline"], env=init_env)
            if database == "mariadb":
                tables = self.maria(f"SHOW TABLES FROM `{name}`;\n").splitlines()
                require(tables and all(re.fullmatch(r"[a-z][a-z_]*", table) for table in tables), "invalid MariaDB inventory")
                readonly = {"atlas_schema_revisions", "core_schema_state", "coordination_transfer_state"}
                self.maria("".join(f"GRANT {'SELECT' if table in readonly else 'SELECT, INSERT, UPDATE, DELETE'} ON `{name}`.`{table}` TO 'qa_runtime_{objects}'@'%';\n" for table in tables))
        return directory, config, env

    def exercise_pinned_core_matrix(self):
        # Go overlays cannot target the module cache. Copy the pinned module
        # into this run's private directory before running its test overlay.
        module = json.loads(self.command(["go", "list", "-m", "-json", "github.com/Zubrium/core/v3"],
                                         env={**self.env, "GOWORK": "off", "GOFLAGS": "-mod=readonly"},
                                         cwd=ROOT / "main").stdout)
        require(module.get("Version") and module.get("Dir") and not module.get("Replace"), "Core must be a pinned module")
        source = self.root / "core-source"
        shutil.copytree(module["Dir"], source)
        for directory, _, _ in os.walk(source):
            Path(directory).chmod(0o700)
        env = {**self.env, "GOWORK": "off", "GOFLAGS": "-race -mod=readonly -v",
               "TEST_ATLAS_BINARY": str(self.atlas), "TEST_CORE_S3_ENDPOINT": "http://127.0.0.1:19000",
               "TEST_CORE_S3_BUCKET": self.bucket, "TEST_CORE_S3_ACCESS_KEY": self.env["AWS_ACCESS_KEY_ID"],
               "TEST_CORE_S3_SECRET_KEY": self.passwords["minio"]}
        for key, name in self.core_databases.items():
            database, objects = key.split("-")
            if database == "postgres":
                runtime = f"postgres://qa_runtime:{self.passwords['runtime']}@127.0.0.1:15432/{name}?sslmode=disable"
                migration = f"postgres://qa:{self.passwords['pg']}@127.0.0.1:15432/{name}?sslmode=disable"
                prefix = "PG"
            else:
                runtime = f"mariadb://qa_core_runtime_{objects}:{self.passwords['runtime']}@127.0.0.1:13306/{name}"
                migration = f"mariadb://qa_migration:{self.passwords['migration']}@127.0.0.1:13306/{name}"
                prefix = "MARIA"
            init_env = {**self.env, "QA_INIT_ENDPOINT": json.dumps({"type": database, "url": migration})}
            self.command([str(self.init), "-destination-env", "QA_INIT_ENDPOINT", "-atlas", str(self.atlas),
                          "-timeout", "60s", "-confirm-new-offline"], env=init_env)
            if database == "mariadb":
                tables = self.maria(f"SHOW TABLES FROM `{name}`;\n").splitlines()
                require(tables and all(re.fullmatch(r"[a-z][a-z_]*", table) for table in tables), "invalid MariaDB inventory")
                readonly = {"atlas_schema_revisions", "core_schema_state", "coordination_transfer_state"}
                self.maria("".join(f"GRANT {'SELECT' if table in readonly else 'SELECT, INSERT, UPDATE, DELETE'} ON `{name}`.`{table}` TO 'qa_core_runtime_{objects}'@'%';\n" for table in tables))
            env[f"TEST_CORE_MATRIX_{prefix}_{objects.upper()}_RUNTIME"] = runtime
            env[f"TEST_CORE_MATRIX_{prefix}_{objects.upper()}_MIGRATION"] = migration
        result = self.command(["python3", "tests/run.py", "e2e", "--run", "^TestDisposableBackendRuntimeMatrix$"],
                              env=env, cwd=source, timeout=900)
        expected = [f"{database}-{objects}" for database in ("sqlite", "postgres", "mariadb") for objects in OBJECTS]
        require(all(re.search(r"--- PASS: TestDisposableBackendRuntimeMatrix/" + re.escape(case) + r"\s", result.stdout)
                    for case in expected), "Core matrix did not pass all six subtests")
        (self.evidence / "core-matrix.txt").write_text(f"PASS 6/6; Core {module['Version']}; race detector\n")

    def start_product(self, config, env, directory):
        self.command([str(self.binary), "--check-config", str(config)], env=env)
        log = (directory / "product.log").open("a")
        prefix = []
        if directory.name == "sqlite-fs":
            cpus = sorted(os.sched_getaffinity(0))[:2]
            require(len(cpus) == 2, "study requires two CPUs")
            prefix = ["taskset", "-c", ",".join(map(str, cpus))]
        self.process = subprocess.Popen(prefix + [str(self.binary), "--suppress-bootstrap-secret", "--config", str(config)], env=env, stdout=log, stderr=subprocess.STDOUT)
        log.close()
        last_status = "no response"
        for _ in range(120):
            if self.process.poll() is not None:
                detail = self.redact((directory / "product.log").read_text()[-3000:])
                raise RuntimeError(f"product exited during startup: {detail}")
            try:
                for path in ("/healthz", "/readyz"):
                    with urllib.request.urlopen("http://127.0.0.1:18080" + path, timeout=2) as response:
                        require(response.status == 204, "unexpected readiness status")
                        if path == "/healthz":
                            require(response.headers.get("X-Zubrium-Build-Identity") == self.identity, "wrong product identity")
                return
            except urllib.error.HTTPError as error:
                last_status = f"{path} HTTP {error.code}"
                time.sleep(1)
            except OSError as error:
                last_status = f"{path} {type(error).__name__}"
                time.sleep(1)
        detail = self.redact((directory / "product.log").read_text()[-3000:])
        raise RuntimeError(f"product readiness timed out ({last_status}): {detail}")

    def stop_product(self):
        if self.process is not None:
            self.process.terminate()
            try:
                self.process.wait(timeout=35)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait(timeout=10)
            self.process = None

    def prepare_sessions(self, admin, case):
        # Distinct credentials of the same disposable principal must remain independent.
        created = admin.request("POST", "/api/admin/principals", {
            "name": f"Session QA {self.run} {case}", "can_manage_administrators": False,
            "group_access": {"content": 1},
        }, status=201)
        self.redactions.add(created["credential"])
        principal = created["id"]
        issued = admin.request("POST", f"/api/admin/principals/{principal}/credentials", {}, status=201)
        self.redactions.add(issued["credential"])
        require(issued["principal_id"] == principal and issued["credential"] != created["credential"],
                "second credential was not issued independently")
        primary = AdminClient(created["credential"])
        secondary = AdminClient(issued["credential"])
        for session in (primary, secondary):
            session.login()
            session.require_principal(principal)
        primary.request("DELETE", "/api/admin/session", extra={"Origin": "https://untrusted.invalid"},
                        denied=(403, "origin_forbidden"))
        primary.require_principal(principal)
        primary.request("DELETE", "/api/admin/session", send_csrf=False, denied=(403, "csrf_forbidden"))
        primary.require_principal(principal)
        return principal, issued["id"], primary, secondary

    def verify_sessions(self, admin, sessions):
        principal, credential_id, primary, secondary = sessions
        primary.require_principal(principal)
        secondary.require_principal(principal)
        admin.request("DELETE", f"/api/admin/credentials/{credential_id}", status=204)
        secondary.request("GET", "/api/admin/session", denied=(401, "unauthorized"))
        AdminClient(secondary.credential).request("POST", "/api/admin/session",
                                                 {"credential": secondary.credential}, denied=(401, "unauthorized"))
        primary.require_principal(principal)
        # Replay the exact pre-logout cookie to distinguish browser clearing from
        # server-side revocation. No credentials or cookies are written to evidence.
        cookie = primary.session_cookie().value
        primary.request("DELETE", "/api/admin/session", status=204)
        require(not any(c.name in ("zubrium_admin_session", "zubrium_admin_csrf") for c in primary.jar),
                "logout left Admin cookies in the browser jar")
        primary.request("GET", "/api/admin/session", extra={"Cookie": f"zubrium_admin_session={cookie}"},
                        denied=(401, "unauthorized"))

    def exercise(self, database, objects):
        print(f"Testing {database}/{objects}", flush=True)
        directory, config, env = self.config(database, objects)
        self.start_product(config, env, directory)
        state = directory / "services.json"
        setup_env = {**env, "E2E_ADMIN_URL": "http://127.0.0.1:18080", "E2E_PUBLIC_URL": "http://127.0.0.1:18081",
                     "E2E_BOOTSTRAP_CREDENTIAL": self.passwords["bootstrap"], "E2E_RUN_ID": f"{self.run}-{database}-{objects}", "E2E_STATE_FILE": str(state)}
        self.command(["node", str(ROOT / "tests/e2e/setup.mjs"), "provision-services"], env=setup_env)
        services = json.loads(state.read_text())["serviceCredentials"]
        self.redactions.update(service["credential"] for service in services.values())
        for key, variable in {"router": "ZUBRIUM_ROUTER_SERVICE_CREDENTIAL", "forms": "ZUBRIUM_FORMS_FILE_SERVICE_CREDENTIAL", "content": "ZUBRIUM_CONTENT_SERVICE_CREDENTIAL", "website": "ZUBRIUM_WEBSITE_SERVICE_CREDENTIAL"}.items():
            env[variable] = services[key]["credential"]
        self.stop_product()
        self.start_product(config, env, directory)
        client = AdminClient(self.passwords["bootstrap"])
        client.login()
        sessions = self.prepare_sessions(client, f"{database}/{objects}")
        client.request("PUT", "/api/admin/content/locales", {"expected_revision": 0, "locales": ["en-US"], "default_locale": "en-US"}, key="qa-locales")
        body = b"disposable persistence file"
        digest = hashlib.sha256(body).hexdigest()
        upload = client.request("POST", "/api/files/uploads", {"name": "fixture.txt", "contentType": "text/plain", "size": len(body), "sha256": digest, "groups": ["features"]}, key="persistence-qa-upload")
        client.request("PUT", f"/api/files/uploads/{upload['id']}/parts/1", body, raw=True, extra={"X-Content-SHA256": digest})
        path = f"/api/files/uploads/{upload['id']}/commit"
        committed = client.request("POST", path, {})
        require(client.request("POST", path, {})['id'] == committed['id'], "upload replay changed file ID")
        file_path = f"/api/files/objects/{committed['id']}/content"
        # MariaDB's cache invalidation loop can overlap a file read. Exercise
        # repeated real reads in addition to Core's deterministic race test.
        for _ in range(30 if database == "mariadb" else 1):
            require(client.request("GET", file_path, raw=True) == body, "file content mismatch")
        study = database == "sqlite" and objects == "fs"
        if study:
            study_env = {**setup_env, **env}
            self.command(["node", str(ROOT / "tests/e2e/setup.mjs"), "study"], env=study_env)
        self.stop_product()
        self.start_product(config, env, directory)
        self.verify_sessions(client, sessions)
        print(f"PASS {database}/{objects} Admin restart, Origin, CSRF, credential revocation, logout replay", flush=True)
        require(client.request("GET", "/api/admin/content/locales")["default_locale"] == "en-US", "locale lost on restart")
        require(client.request("POST", path, {})["id"] == committed["id"], "restart replay changed file ID")
        require(client.request("GET", file_path, raw=True) == body, "file lost on restart")
        if study:
            self.command(["node", str(ROOT / "tests/e2e/setup.mjs"), "study-replay"], env=study_env)
            trial = json.loads(state.read_text())["study"]
            for file_id, expected in zip(trial["files"], trial["digests"], strict=True):
                data = client.request("GET", f"/api/files/objects/{file_id}/content", raw=True)
                require(hashlib.sha256(data).hexdigest() == expected, "study digest mismatch")
            print("PASS SQLite/FS study 2 CPU, 3 parallel uploads, restart, replay, digests", flush=True)
        client.request("DELETE", "/api/admin/session")
        self.stop_product()

    def cleanup(self):
        self.stop_product()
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


class AdminClient:
    def __init__(self, credential):
        self.credential = credential
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def request(self, method, path, body=None, *, key=None, raw=False, extra=None, send_csrf=True,
                status=None, denied=None):
        headers = {"Origin": "http://127.0.0.1:18080", **(extra or {})}
        csrf = next((cookie.value for cookie in self.jar if cookie.name == "zubrium_admin_csrf"), None)
        if csrf and send_csrf:
            headers["X-CSRF-Token"] = csrf
        if key:
            headers["Idempotency-Key"] = key
        data = body if raw else (json.dumps(body).encode() if body is not None else None)
        if data is not None:
            headers["Content-Type"] = "application/octet-stream" if raw else "application/json"
        request = urllib.request.Request("http://127.0.0.1:18080" + path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(request, timeout=30) as response:
                require(denied is None and (status is None or response.status == status),
                        f"unexpected {method} {path} HTTP {response.status}")
                content = response.read()
        except urllib.error.HTTPError as error:
            with error:
                if denied is None or error.code != denied[0]:
                    raise RuntimeError(f"{method} {path} returned {error.code}") from None
                require(json.load(error).get("error") == denied[1], f"{method} {path} wrong denial reason")
                return None
        return content if raw else json.loads(content) if content else None

    def session_cookie(self):
        cookies = [c for c in self.jar if c.name == "zubrium_admin_session"]
        require(len(cookies) == 1 and cookies[0].value and cookies[0].path == "/api" and
                cookies[0].has_nonstandard_attr("HttpOnly"), "missing or unsafe Admin session cookie")
        return cookies[0]

    def login(self):
        result = self.request("POST", "/api/admin/session", {"credential": self.credential}, status=201)
        require(result.get("principal") and any(c.name == "zubrium_admin_csrf" and c.value for c in self.jar),
                "login failed")
        self.session_cookie()

    def require_principal(self, expected):
        result = self.request("GET", "/api/admin/session", status=200)
        require(result["principal"]["id"] == expected, "Admin session changed principal")


def main():
    matrix = Matrix()
    matrix.preflight()
    try:
        matrix.start_services()
        matrix.exercise_pinned_core_matrix()
        for database in DATABASES:
            for objects in OBJECTS:
                matrix.exercise(database, objects)
                matrix.results.append(f"{database}/{objects}=PASS")
        return 0
    finally:
        (matrix.evidence / "results.txt").write_text("\n".join(matrix.results) + f"\npassed={len(matrix.results)}/6\n")
        matrix.cleanup()
        if matrix.cleanup_errors:
            raise RuntimeError("cleanup failed")


if __name__ == "__main__":
    raise SystemExit(main())
