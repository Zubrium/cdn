"""Build deterministic feature ZIPs into an explicitly supplied new directory."""
from pathlib import Path
import sys
import zipfile

root = Path(__file__).resolve().parent
if len(sys.argv) != 2:
    raise SystemExit("usage: python3 build.py NEW_OUTPUT_DIRECTORY")
output = Path(sys.argv[1])
output.mkdir(parents=True, exist_ok=False)
for feature in ("document", "layout", "button", "article", "client-panel", "incompatible-article", "failing-article"):
    with zipfile.ZipFile(output / (feature + ".zip"), "x", compression=zipfile.ZIP_DEFLATED) as archive:
        for name in ("manifest.json", "entry.mjs", "style.css"):
            info = zipfile.ZipInfo(name, (2026, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            info.external_attr = 0o100644 << 16
            archive.writestr(info, (root / feature / name).read_bytes())
