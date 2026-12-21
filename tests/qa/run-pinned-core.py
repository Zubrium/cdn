#!/usr/bin/env python3
"""Run Go checks against the Core version pinned by the CDN."""
import sys
from pinned_core import run

if __name__ == "__main__":
    raise SystemExit(run(sys.argv[1:]))
