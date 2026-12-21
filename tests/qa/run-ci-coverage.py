#!/usr/bin/env python3
"""Run coverage against fresh databases in the disposable GitHub service."""

import os
import re
import subprocess
from urllib.parse import unquote, urlsplit, urlunsplit


def coverage_databases(environment: dict[str, str]) -> tuple[dict[str, str], list[str]]:
    result = environment.copy()
    databases: set[str] = set()
    for key, value in environment.items():
        if not (key.startswith(("TEST_CORE_", "TEST_COORDINATOR_")) and key.endswith("_DATABASE_URL")
                or key in ("TEST_SESSION_MODES_DATABASE_URL", "TEST_CACHE_INVALIDATION_RECONNECT_DATABASE_URL")):
            continue
        url = urlsplit(value)
        name = url.path.removeprefix("/")
        if (url.scheme != "postgres" or url.hostname != "localhost" or url.port != 5432
                or not re.fullmatch(r"zubrium_core_qa_[a-z0-9_]+_ci", name)):
            raise ValueError(f"{key} is not a disposable CI database")
        target = name.removesuffix("_ci") + "_coverage_ci"
        if len(target) > 63:
            raise ValueError(f"{key} exceeds PostgreSQL's identifier limit")
        databases.add(target)
        result[key] = urlunsplit(url._replace(path="/" + target))
    if not databases:
        raise ValueError("No disposable CI databases configured")
    return result, sorted(databases)


def main() -> None:
    if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
        raise SystemExit("Coverage provisioning is restricted to GitHub-hosted CI")
    environment, databases = coverage_databases(dict(os.environ))
    admin = urlsplit(os.environ["TEST_CORE_DATABASE_URL"])
    if admin.username != "qa" or not admin.password:
        raise SystemExit("Missing disposable CI database administrator")
    pg_env = {**os.environ, "PGPASSWORD": unquote(admin.password)}
    for database in databases:
        subprocess.run(["createdb", "-h", "127.0.0.1", "-p", "5432", "-U", "qa", database],
                       env=pg_env, check=True)
    subprocess.run(["make", "coverage"], env=environment, check=True)


if __name__ == "__main__":
    main()
