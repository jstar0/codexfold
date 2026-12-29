"""Keep only counts and outcomes. Missing jobs must show up in the table."""
import json
import os
from pathlib import Path
import sys

PLATFORMS = {
    "ubuntu-22": "Ubuntu 22.04",
    "ubuntu-arm": "Ubuntu 24.04 arm64",
    "ubuntu-26": "Ubuntu 26.04",
    "windows": "Windows Server",
    "mac": "macOS 27",
}


def save(job):
    values = Path("measurements.json")
    data = json.loads(values.read_text()) if values.exists() else {}
    data["outcome"] = os.environ["OUTCOME"]
    data["install"] = os.environ["INSTALL"]
    Path(f"row-{job}.json").write_text(json.dumps(data))


def report():
    source = os.environ["SOURCE"]
    print(f"### Release tests for {source} at {os.environ['COMMIT'][:12]}\n")
    print("| System | Install or build | Operations | Kills | Longest restart | CPU per idle minute | Folded / originals / loose | Result |")
    print("|---|---|---:|---:|---:|---|---|---|")
    failed = False
    for job, label in PLATFORMS.items():
        file = Path(f"row-{job}.json")
        row = json.loads(file.read_text()) if file.exists() else {}
        result = row.get("outcome", "missing")
        if job in ("ubuntu-26", "windows", "mac") and not row.get("kills") and result == "success":
            result = "no measurements"
        install = row.get("install", "missing")
        failed |= result != "success" or install != "success"
        if job == "mac":
            install = "App from source, " + install
        cpu = " → ".join(f"{n}%" for n in row.get("cpu", [])) or "—"
        counts = " / ".join(map(str, row.get("counts", []))) or "—"
        delay = f"{row['restart']} s" if "restart" in row else "—"
        print(f"| {label} | {install} | {row.get('operations', '—')} | {row.get('kills', '—')} | {delay} | {cpu} | {counts} | {result} |")
        if row.get("returned"):
            print(f"| {label} | {row['returned']} deletions interrupted by a kill left the original file | | | | | | |")
    print("\nCPU is a percentage of one core for each minute after writes stopped. Counts are from the final minute.")
    print("Ubuntu 22.04 and arm64 run the installation test only. The Mac uses an ad-hoc test signature.")
    if source.isdigit():
        print("Linux and Windows used CI artifacts. The Mac built the CLI and App at the run's head commit.")
    if failed:
        raise SystemExit(1)


if __name__ == "__main__":
    if len(sys.argv) == 2:
        save(sys.argv[1])
    else:
        report()
