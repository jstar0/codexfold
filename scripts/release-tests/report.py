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


def outcome(job, row):
    status = row.get("outcome", "missing")
    if status != "success":
        return status
    if row.get("install") != "success":
        return "install incomplete"
    if job in ("ubuntu-26", "windows", "mac"):
        if not row.get("kills") or not row.get("operations") or not row.get("verified"):
            return "incomplete"
        if len(row.get("cpu", [])) < 5 or len(row.get("counts", [])) != 3:
            return "idle data missing"
    return status


def report():
    source = os.environ["SOURCE"]
    revision = os.environ["COMMIT"][:12]
    title = f"for {source} at {revision}" if revision else "without a valid source"
    print(f"### Release tests {title}\n")
    print("| System | Install or build | Operations | Kills | Longest restart | Last change | CPU per idle minute | Folded / originals / loose | Result |")
    print("|---|---|---:|---:|---:|---:|---|---|---|")
    notes = []
    failed = False
    for job, label in PLATFORMS.items():
        file = Path(f"row-{job}.json")
        row = json.loads(file.read_text()) if file.exists() else {}
        result = outcome(job, row)
        failed |= result != "success"
        install = row.get("install", "missing")
        if job == "mac":
            install = "App from source, " + install
        cpu = " → ".join(f"{n}%" for n in row.get("cpu", [])) or "—"
        counts = " / ".join(map(str, row.get("counts", []))) or "—"
        delay = f"{row['restart']} s" if row.get("kills") and "restart" in row else "—"
        last = f"{row['last_change']} s" if "last_change" in row else "—"
        print(f"| {label} | {install} | {row.get('operations', '—')} | {row.get('kills', '—')} "
              f"| {delay} | {last} | {cpu} | {counts} | {result} |")
        if row.get("returned"):
            notes.append(f"{label} saw {row['returned']} deletions overlap a kill and leave the old bytes.")
        if row.get("cpu") and row.get("last_change", 0) > len(row["cpu"]) * 60 - 120:
            notes.append(f"{label} still had changes in the last two minutes.")
    print("\nLast change is the last observed change in the three counts after writes stopped, "
          "sampled every ten seconds. Zero means no observed change. CPU is the service's share of one core.")
    print("Ubuntu 22.04 and arm64 run the installation test only. The Mac uses an ad-hoc test signature.")
    if source.isdigit():
        print("Linux and Windows used CI artifacts. The Mac built the CLI and App at the run's head commit.")
    for note in notes:
        print(f"\n- {note}")
    if failed:
        raise SystemExit(1)


if __name__ == "__main__":
    if len(sys.argv) == 2:
        save(sys.argv[1])
    else:
        report()
