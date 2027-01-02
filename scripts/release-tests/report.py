"""Keep only counts and outcomes. Missing jobs must show up in the table."""
import json
import os
from pathlib import Path
import sys

from files import FIRST_WINDOWS_SETUP, VERSION

PLATFORMS = {
    "ubuntu-22": "Ubuntu 22.04",
    "ubuntu-arm": "Ubuntu 24.04 arm64",
    "ubuntu-26": "Ubuntu 26.04",
    "windows": "Windows Server",
    "macos-26": "macOS 26",
    "macos-27": "macOS 27",
    "macos-26-setup": "macOS 26, first window",
    "macos-27-setup": "macOS 27, first window",
    "macos-26-spare": "macOS 26, without the extension",
    "macos-27-spare": "macOS 27, without the extension",
}
PRESSURE = ("ubuntu-26", "windows", "macos-26", "macos-27", "macos-26-spare", "macos-27-spare")


def save(job):
    values = Path("measurements.json")
    data = json.loads(values.read_text()) if values.exists() else {}
    data["outcome"] = os.environ["OUTCOME"]
    data["install"] = os.environ["INSTALL"]
    data["previous"] = os.environ["PREVIOUS"]
    Path(f"row-{job}.json").write_text(json.dumps(data))


def outcome(job, row, source):
    status = row.get("outcome", "missing")
    if status != "success":
        return status
    if row.get("install") != "success":
        return "install incomplete"
    previous = row.get("previous")
    if job.startswith("macos-"):
        if previous != "":
            return "unexpected update"
    elif job == "windows" and source == FIRST_WINDOWS_SETUP:
        if previous != "":
            return "unexpected update"
    elif not previous or not VERSION.fullmatch(previous) or previous == source:
        return "previous version missing or invalid"
    if job in PRESSURE:
        if not row.get("kills") or not row.get("operations") or not row.get("verified"):
            return "incomplete"
        if len(row.get("cpu", [])) < 5 or len(row.get("counts", [])) != 3:
            return "idle data missing"
        if "retained" not in row or "deferred" not in row:
            return "warning counts missing"
    return status


def report():
    source = os.environ["SOURCE"]
    revision = os.environ["COMMIT"][:12]
    title = f"for {source} at {revision}" if revision else "without a valid source"
    print(f"### Release tests {title}\n")
    print("| System | Install and update from | Operations | Kills | Longest restart | Last change | CPU per idle minute | Folded / originals / loose | Retained / deferred | Result |")
    print("|---|---|---:|---:|---:|---:|---|---|---:|---|")
    notes = []
    failed = False
    for job, label in PLATFORMS.items():
        file = Path(f"row-{job}.json")
        row = json.loads(file.read_text()) if file.exists() else {}
        result = outcome(job, row, source)
        failed |= result != "success"
        install = row.get("install", "missing")
        if job.startswith("macos-") and install == "success":
            install = "built from source"
        elif row.get("previous"):
            install += " · " + row["previous"]
        elif job == "windows" and source == FIRST_WINDOWS_SETUP:
            install += " · install only, no earlier setup"
        cpu = " → ".join(f"{n}%" for n in row.get("cpu", [])) or "—"
        counts = " / ".join(map(str, row.get("counts", []))) or "—"
        delay = f"{row['restart']} s" if row.get("kills") and "restart" in row else "—"
        last = f"{row['last_change']} s" if "last_change" in row else "—"
        warnings = f"{row['retained']} / {row['deferred']}" if "retained" in row and "deferred" in row else "—"
        print(f"| {label} | {install} | {row.get('operations', '—')} | {row.get('kills', '—')} "
              f"| {delay} | {last} | {cpu} | {counts} | {warnings} | {result} |")
        if row.get("returned"):
            notes.append(f"{label} saw {row['returned']} deletions overlap a kill and leave the old bytes.")
        if row.get("cpu") and row.get("last_change", 0) > len(row["cpu"]) * 60 - 120:
            notes.append(f"{label} still had changes in the last two minutes.")
    print("\nLast change is the last observed change in the three counts after writes stopped, "
          "sampled every ten seconds. Zero means no observed change. CPU is the service's share of one core.")
    print("Retained / deferred counts service log lines about retained sessions and deferred reloads across all restarts.")
    print("Ubuntu 22.04 and arm64 run installation, update and removal without the separate pressure test.")
    print("macOS runs the App of this revision without a signature. The first window sets it up, and then it is updated and removed.")
    for note in notes:
        print(f"\n- {note}")
    if failed:
        raise SystemExit(1)


if __name__ == "__main__":
    if len(sys.argv) == 2:
        save(sys.argv[1])
    else:
        report()
