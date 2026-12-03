"""Write a run-scoped Docker CLI boundary for sandbox child processes."""

import os
from pathlib import Path
import re
import shlex
import sys


_CONTEXT_NAME = re.compile(r"[A-Za-z0-9_.-]+\Z")


def write_context_wrapper(
    target: Path,
    docker_binary: Path,
    context: str,
    docker_config_dir: Path,
) -> None:
    """Create an executable wrapper that pins every child Docker command."""
    target = Path(target)
    docker_binary = Path(docker_binary)
    docker_config_dir = Path(docker_config_dir)

    if not _CONTEXT_NAME.fullmatch(context) or context == "default":
        raise ValueError("a non-default explicit Docker context is required")
    if not docker_binary.is_absolute() or not docker_binary.is_file() or not os.access(docker_binary, os.X_OK):
        raise ValueError("Docker binary must be an absolute executable path")
    if docker_config_dir.is_symlink() or not docker_config_dir.is_dir():
        raise ValueError("Docker config must be a run-scoped directory")
    config_file = docker_config_dir / "config.json"
    if config_file.is_symlink() or not config_file.is_file():
        raise ValueError("Docker config must contain a regular config.json")
    if target.exists() or target.is_symlink() or not target.parent.is_dir():
        raise ValueError("wrapper target must be a new file under an existing directory")

    script = "\n".join(
        (
            "#!/bin/sh",
            "set -eu",
            "export DOCKER_CONTEXT=" + shlex.quote(context),
            "export DOCKER_CONFIG=" + shlex.quote(str(docker_config_dir)),
            "exec " + shlex.quote(str(docker_binary)) + " --context " + shlex.quote(context) + ' "$@"',
            "",
        )
    )
    descriptor = os.open(target, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o700)
    try:
        with os.fdopen(descriptor, "w", encoding="utf-8") as output:
            output.write(script)
    except Exception:
        target.unlink(missing_ok=True)
        raise
    target.chmod(0o700)


def main(argv: list[str]) -> int:
    if len(argv) != 4:
        print("usage: context_wrapper.py TARGET DOCKER_BINARY CONTEXT DOCKER_CONFIG_DIR", file=sys.stderr)
        return 64
    target, docker_binary, context, docker_config_dir = argv
    try:
        write_context_wrapper(Path(target), Path(docker_binary), context, Path(docker_config_dir))
    except (OSError, ValueError) as error:
        print("context wrapper: " + str(error), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
