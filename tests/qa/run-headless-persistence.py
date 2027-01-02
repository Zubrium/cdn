#!/usr/bin/env python3
"""Exercise HCL publication and restart on six run-owned storage combinations."""
import importlib.util
import json
from pathlib import Path
import re
import sys

ROOT = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location("persistence", ROOT / "tests/qa/persistence_fixture.py")
if spec is None or spec.loader is None:
    raise SystemExit("cannot load disposable persistence harness")
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


def main():
    matrix = module.Matrix()
    matrix.preflight()
    try:
        matrix.start_services()
        overlay = matrix.root / "overlay.json"
        overlay.write_text(matrix.command(["python3", "tests/go-overlay.py"]).stdout)
        overlay.chmod(0o600)
        for database in module.DATABASES:
            for objects in module.OBJECTS:
                key = f"{database}-{objects}"
                env = {**matrix.env, "TEST_CONFIGURATION_STORAGE": key,
                       "TEST_CONFIGURATION_RUN_ID": matrix.run,
                       "TEST_CONFIGURATION_ATLAS": str(matrix.atlas),
                       "TEST_CONFIGURATION_BUCKET": matrix.bucket,
                       "QA_S3_KEY": matrix.env["AWS_ACCESS_KEY_ID"],
                       "QA_S3_SECRET": matrix.passwords["minio"]}
                if database != "sqlite":
                    name = matrix.databases[key]
                    if database == "postgres":
                        env["QA_DB_URL"] = f"postgres://qa_runtime:{matrix.passwords['runtime']}@127.0.0.1:15432/{name}?sslmode=disable"
                        env["QA_MIGRATION_URL"] = f"postgres://qa:{matrix.passwords['pg']}@127.0.0.1:15432/{name}?sslmode=disable"
                    else:
                        env["QA_DB_URL"] = f"mariadb://qa_runtime_{objects}:{matrix.passwords['runtime']}@127.0.0.1:13306/{name}"
                        env["QA_MIGRATION_URL"] = f"mariadb://qa_migration:{matrix.passwords['migration']}@127.0.0.1:13306/{name}"
                    init_env = {**env, "QA_INIT_ENDPOINT": json.dumps({"type": database, "url": env["QA_MIGRATION_URL"]})}
                    matrix.command([str(matrix.init), "-destination-env", "QA_INIT_ENDPOINT", "-atlas", str(matrix.atlas),
                                    "-timeout", "60s", "-confirm-new-offline"], env=init_env)
                    if database == "mariadb":
                        tables = matrix.maria(f"SHOW TABLES FROM `{name}`;\n").splitlines()
                        module.require(tables and all(re.fullmatch(r"[a-z][a-z_]*", t) for t in tables), "invalid table inventory")
                        readonly = {"atlas_schema_revisions", "core_schema_state", "coordination_transfer_state"}
                        matrix.maria("".join(f"GRANT {'SELECT' if t in readonly else 'SELECT, INSERT, UPDATE, DELETE'} "
                                             f"ON `{name}`.`{t}` TO 'qa_runtime_{objects}'@'%';\n" for t in tables))
                matrix.command(["go", "test", "-count=1", "-tags=full,configuration_acceptance",
                                "-overlay=" + str(overlay), "./internal/composition",
                                "-run", "^TestConfigurationCDNHeadless$"], env=env, cwd=ROOT / "main", timeout=1200)
                matrix.results.append(f"{key}=PASS")
        return 0
    finally:
        (matrix.evidence / "results.txt").write_text("\n".join(matrix.results) + f"\npassed={len(matrix.results)}/6\n")
        matrix.cleanup()
        if matrix.cleanup_errors:
            raise RuntimeError("cleanup failed")


if __name__ == "__main__":
    sys.exit(main())
