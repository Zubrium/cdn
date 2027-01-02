#!/usr/bin/env python3
"""Add bounded, redacted error categories to the pinned Core in diagnostic tests only."""
import json
from pathlib import Path
import subprocess
import shutil
import re
import sys

directory = Path(sys.argv[1])
module = subprocess.check_output(
    ["go", "list", "-m", "-f", "{{.Dir}}", "github.com/Zubrium/core/v3"], text=True
).strip()
if not module:
    raise SystemExit("Pinned Core module is not downloaded")
core = directory / "core"
shutil.copytree(module, core)
source = core / "application/data/service.go"
source.chmod(0o644)
text = source.read_text()
imports = 'import (\n'
entry = 'func moduleDataStoreError(err error) error {'
if text.count(imports) != 1 or text.count(entry) != 1:
    raise SystemExit("Core diagnostic overlay does not match the pinned source")
text = text.replace(imports, imports + '\t"fmt"\n\t"os"\n\t"sync/atomic"\n', 1)
diagnostic = r"""
var diagnosticErrors atomic.Uint64

func diagnosticDataError(err error) {
    if err == nil || errors.Is(err, ErrModuleDataNotFound) || errors.Is(err, ErrModuleDataConflict) ||
        errors.Is(err, ErrModuleDataInvalid) || errors.Is(err, ErrModuleDataLimitExceeded) {
        return
    }
    message := strings.ToLower(err.Error())
    category := "other"
    for _, candidate := range []struct{ match, label string }{
        {"locked", "locked"}, {"busy", "busy"}, {"deadline", "deadline"},
        {"overload", "overload"}, {"cancel", "cancelled"}, {"unavailable", "unavailable"},
    } {
        if strings.Contains(message, candidate.match) {
            category = candidate.label
            break
        }
    }
    if diagnosticErrors.Add(1) <= 100 {
        fmt.Fprintf(os.Stderr, "CORE_DATA_DIAGNOSTIC category=%s type=%T unknown=%t\n",
            category, err, errors.Is(err, domainengine.ErrOutcomeUnknown))
    }
}
"""
text = text.replace(entry, diagnostic + "\n" + entry + "\n\tdiagnosticDataError(err)", 1)
source.write_text(text)
root = Path.cwd().parent
work = (root / "go.work").read_text()
work = re.sub(r"(?<!\S)\./[^\s)]+", lambda m: json.dumps(str(root / m.group()[2:])), work)
work += "\nreplace github.com/Zubrium/core/v3 => " + json.dumps(str(core)) + "\n"
(directory / "go.work").write_text(work)
