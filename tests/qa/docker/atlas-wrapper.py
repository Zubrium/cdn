#!/usr/bin/env python3
"""Run the pinned Atlas image against disposable host-side migration inputs."""

import os
import pathlib
import subprocess
import sys
from urllib.parse import unquote, urlparse


IMAGE = "arigaio/atlas:1.3.0"


def local_file_path(value: str) -> pathlib.Path:
    """Decode a file URL before using its host-side path."""
    return pathlib.Path(unquote(urlparse(value).path))


def docker_command(arguments: list[str]) -> tuple[list[str], dict[str, str]]:
    """Require the caller to identify an isolated Docker context and config."""
    context = os.environ.get("DOCKER_CONTEXT", "").strip()
    config = os.environ.get("DOCKER_CONFIG", "").strip()
    if not context or not config or not (pathlib.Path(config) / "config.json").is_file():
        raise ValueError("Atlas runner requires an explicit Docker context and sanitized Docker config")
    environment = os.environ.copy()
    environment["DOCKER_CONTEXT"] = context
    environment["DOCKER_CONFIG"] = config
    return ["docker", "--context", context, *arguments], environment


def main() -> int:
    args = sys.argv[1:]
    try:
        command, docker_env = docker_command([])
    except ValueError as error:
        print(str(error), file=sys.stderr)
        return 2

    if args == ["version"]:
        result = subprocess.run([*command, "run", "--rm", IMAGE, "version"], capture_output=True, text=True, check=False, env=docker_env)
        for line in result.stdout.splitlines():
            if line.startswith("atlas ") and " version " in line:
                print(line)
                break
        if result.returncode:
            sys.stderr.write(result.stderr)
        return result.returncode

    try:
        config_index = args.index("--config")
        config_arg = args[config_index + 1]
    except (ValueError, IndexError):
        print("atlas wrapper requires --config", file=sys.stderr)
        return 2

    stage = local_file_path(config_arg).parent
    if not stage.is_dir():
        print("staged Atlas directory does not exist", file=sys.stderr)
        return 2

    rewritten = []
    for arg in args:
        parsed = urlparse(arg)
        if parsed.scheme == "file":
            rewritten.append("file:///atlas-stage/" + local_file_path(arg).name)
        else:
            rewritten.append(arg)

    command = [
        *command,
        "run",
        "--rm",
        "--add-host=host.docker.internal:host-gateway",
        "-v",
        f"{stage}:/atlas-stage:ro",
    ]
    for key in (
        "PATH",
        "HOME",
        "TMPDIR",
        "SSL_CERT_FILE",
        "SSL_CERT_DIR",
        "ATLAS_NO_UPDATE_NOTIFIER",
        "ZUBRIUM_CORE_DATABASE_URL",
        "ZUBRIUM_CORE_MIGRATION_DATABASE_URL",
        "ZUBRIUM_CORE_MIGRATION_DIR",
    ):
        value = os.environ.get(key)
        if value is None:
            continue
        if key.endswith("_DATABASE_URL"):
            value = value.replace("@127.0.0.1:", "@host.docker.internal:")
        if key.endswith("_DIR") and value.startswith("file://"):
            value = "file:///atlas-stage/" + local_file_path(value).name
        command.extend(["-e", f"{key}={value}"])
    command.append(IMAGE)
    command.extend(rewritten)
    return subprocess.call(command, env=docker_env)


if __name__ == "__main__":
    raise SystemExit(main())
