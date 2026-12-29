"""Record a single unlink through deactivation. The service is never killed."""
from hashlib import sha256
import json
import os
from pathlib import Path
import sys
import tempfile
from time import monotonic, time_ns

from pressure import Service, run, read, wait_for

if (sys.platform != "darwin" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted"
        or os.environ.get("GITHUB_ACTIONS") != "true"):
    raise SystemExit("Disposable GitHub macOS runner required.")

start = monotonic()
home = Path(tempfile.mkdtemp(prefix="unlink-"))
os.environ["CODEX_HOME"] = str(home)
(home / "archived_sessions").mkdir()
directory = home / "sessions/05"
directory.mkdir(parents=True)
live = directory / "control.bin"
victim = directory / "file-00077.bin"
other = directory / "other.bin"
files = {p: (p.name.encode() + bytes(range(256))) * 400 for p in (live, victim, other)}
for p, data in files.items():
    p.write_bytes(data)
    os.utime(p, (1700000000, 1700000000))

binary = Path(sys.argv[1]).resolve(strict=True)
service = Service(binary, home)
trace = home / "calls.log"
service.command += ["--operation-trace", trace]
faults = []


def event(*data):
    print("EVENT", round(monotonic() - start, 4), time_ns(), *data, flush=True)


def identity(data):
    return "absent" if data is None else f"{len(data)}:{sha256(data).hexdigest()}"


def note(phase):
    routes = sorted(json.loads(p.read_text())["route"] for p in (service.store / "fs/deletions").glob("*.json"))
    native = sorted(p.name for p in (home / "fold-native").rglob("*.bin"))
    event(phase, "notes", routes, "native", native, "counts", service.counts())


def inspect(phase, absent):
    entries = sorted(os.listdir(directory))
    event(phase, "names", entries)
    for path, expected in files.items():
        data = read(path)
        event(phase, path.name, identity(data))
        if data != (None if path in absent else expected) or (path.name in entries) != (path not in absent):
            faults.append(f"{path.name} {phase}")


def unlink(path):
    event("request", path.name)
    try:
        path.unlink()
    except OSError as err:
        event("returned error", err.errno)
        return False
    event("returned success", path.name)
    return True


def calls(phase, since):
    lines = trace.read_text().splitlines()[since:]
    event(phase, "unlink replies", [s for s in lines if "operation=unlink " in s],
          "requests", len(lines), "errors", [s for s in lines if "status=" in s and "status=0 " not in s][-5:])
    return since + len(lines)


try:
    service.start()
    event("started", service.process.pid)
    run(binary, "fs", "namespace", "activate", "--apply")
    event("initial", live.stat().st_ino, "counts", service.counts())
    wait_for("all folded", lambda: service.counts()[:2] == (3, 0))
    note("before")
    inspect("before", set())
    assert not faults
    event("folded", live.stat().st_ino)
    success = unlink(live)
    if not success:
        faults.append("refused")
    absent = {live} if success else set()
    inspect("live", absent)
    note("live")
    calls("live", 0)
    if faults:
        event("DISCREPANCY, no further writes by client", faults)
    event("restored", run(binary, "fs", "restore-all", "--apply", timeout=90)[-400:])
    inspect("restored", absent)
    run("umount", service.mount)
    service.stop()
    run(binary, "fs", "namespace", "deactivate", "--apply")
    assert not (home / "sessions").is_symlink()
    inspect("ordinary", absent)
    if faults:
        raise AssertionError(faults)
    if not success:
        raise AssertionError("deletion refused, but the file remained intact")
finally:
    if service.process is not None and service.process.poll() is None:
        service.stop()
