"""Does a refused `pack build` go away once the service has run again?

Stops the service again and again while files change and are folded. When
`pack build` refuses because of a session state, the service starts again,
comes to rest and is stopped, and the same command runs a second time.
Use only on disposable GitHub runners."""
from collections import Counter
import os
from pathlib import Path
import random
import re
import subprocess
import sys
import tempfile
import threading
from time import monotonic, sleep

import pressure
from pressure import Service, change, compare, run, wait_for

if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
    raise SystemExit("only on a disposable GitHub runner")
binary, seed, minutes = Path(sys.argv[1]).resolve(strict=True), int(sys.argv[2]), float(sys.argv[3])
home = Path(tempfile.mkdtemp(prefix="fold-refused-")).resolve()
os.environ["CODEX_HOME"] = str(home)
(home / "archived_sessions").mkdir()
rng = random.Random(seed)
pieces = [rng.randbytes(1400) for _ in range(200)]
files = {}
for i in range(200):
    path = home / ("archived_sessions" if i % 5 == 0 else "sessions") / f"{i % 12:02}" / f"file-{i:05}.bin"
    path.parent.mkdir(parents=True, exist_ok=True)
    files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
    path.write_bytes(files[path])
service = Service(binary, home)
sessions = service.store / "fs/sessions"
generators = [random.Random(seed * 100 + n) for n in range(4)]
leftovers = [{} for _ in range(4)]
paths = [list(files)[n::4] for n in range(4)]
operations = [0] * 4
tally = Counter()


def say(*what):
    print("RESULT", *what, flush=True)


def incomplete():
    found = []
    for directory in sessions.iterdir():
        if not (directory / "state.json").exists():
            found.append(directory.name)
    return found


def burst(rounds, stop_at_incomplete):
    """Four programs change files. Ends the service while a session is recorded, if that is seen."""
    done, errors = threading.Event(), []

    def writer(n):
        try:
            while not done.is_set():
                path = generators[n].choice(paths[n])
                files[path], _, _ = change(generators[n], service, path, files[path], leftovers[n])
                operations[n] += 1
                sleep(generators[n].random() * 0.1)
        except Exception as error:  # noqa: BLE001
            errors.append(error)

    writers = [threading.Thread(target=writer, args=(n,), daemon=True) for n in range(4)]
    for w in writers:
        w.start()
    sleep(rng.uniform(4, 8))
    done.set()
    for w in writers:
        w.join(100)
    if errors or any(w.is_alive() for w in writers):
        raise errors[0] if errors else TimeoutError("a writer hangs")
    seen, end = [], monotonic() + (6 if stop_at_incomplete else rng.random() * 3)
    while monotonic() < end:
        if stop_at_incomplete and (seen := incomplete()):
            break
        sleep(0.0005 if stop_at_incomplete else 0.05)
    service.stop(crash=True)
    return seen


def pack():
    """The sessions that `pack build` names, with the reason."""
    end = monotonic() + 60
    while True:
        build = subprocess.run([binary, "pack", "build", "--store", service.store], capture_output=True, text=True, timeout=600)
        if build.returncode == 0:
            return {}
        if build.stderr.strip() == 'error: operation lock is already held: "objects"' and monotonic() < end:
            sleep(0.5)
            continue
        found = re.findall(r"ISSUE\[(.*?)\] SESSION\[(.*?)\] ERROR\[(.*?)\](?= ISSUE|\s*$)", build.stderr)
        if not found:
            raise AssertionError(f"another error: {build.stderr[-1500:]}")
        return {session: (kind, reason) for kind, session, reason in found}


def rest():
    before, since, end = service.counts(), monotonic(), monotonic() + 240
    while monotonic() - since < 20:
        if monotonic() > end:
            return False
        sleep(1)
        if (now := service.counts()) != before:
            before, since = now, monotonic()
    return True


def look(session):
    directory = sessions / session
    if not directory.exists():
        print("   gone:", session)
        return
    for path in sorted(directory.rglob("*")):
        print("  ", path.relative_to(sessions), path.stat().st_size if path.is_file() else "folder", flush=True)


service.start()
run(binary, "fs", "namespace", "activate", "--apply")
wait_for("first fold", lambda: service.counts()[0] > 0)
end, stops = monotonic() + minutes * 60, 0
while monotonic() < end:
    stops += 1
    seen = burst(stops, stops % 3 != 0)
    tally["stopped while a session was incomplete"] += bool(seen)
    refused = pack()
    if refused:
        tally["refused"] += 1
        for session, (kind, reason) in refused.items():
            tally[f"refused for {kind}"] += 1
            print(f"stop {stops}: {kind} {session}: {reason[:600]}", flush=True)
            look(session)
        service.start()
        quiet = rest()
        service.stop()
        again = pack()
        same = sorted(set(refused) & set(again))
        tally["fine after the service ran again"] += not again
        tally["STILL REFUSED"] += bool(again)
        print(f"stop {stops}: came to rest {quiet}, refused again {again}, the same session {same}", flush=True)
        for session in again:
            look(session)
        for name in refused:
            print("   afterwards:", name, "present" if (sessions / name).exists() else "gone", flush=True)
    service.start()
    compare({p: d for p, d in files.items()} | {p: d for l in leftovers for p, d in l.items()}, service.history)
say(f"seed {seed}: {sum(operations)} operations, {stops} stops, {dict(tally)}")
for l in leftovers:
    files.update(l)
say("came to rest", rest())
compare(files, service.history)
service.check_store()
restored = run(binary, "fs", "restore-all", "--apply", timeout=900)
say(restored)
if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
    raise AssertionError("incomplete restore")
service.stop()
run(binary, "fs", "namespace", "deactivate", "--apply")
compare(files, service.history)
say("every file is right as an ordinary file")
if tally["STILL REFUSED"]:
    raise SystemExit("still refused after the service ran again")
