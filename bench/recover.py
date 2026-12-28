#!/usr/bin/env python3
"""How long files cannot be read after the service was killed in the middle of folding.

recover.py CODEXFOLD LABEL KILLS NEW_FILES [install argument ...]   (Linux and Windows)
With DELETE=n in the environment, n folded files are deleted right before each kill."""
import json, os, random, subprocess, sys, tempfile, time
from pathlib import Path

program, label, kills, new = str(Path(sys.argv[1]).resolve()), sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
extra = sys.argv[5:]
windows = os.name == "nt"
home = Path(tempfile.mkdtemp(dir=os.environ.get("BENCH_DIR"))) / "codex"
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
rng = random.Random(7)
delete = int(os.environ.get("DELETE") or 0)
expected = {}


def run(*args, check=True):
    done = subprocess.run([program, *args], text=True, capture_output=True, errors="replace")
    if check and done.returncode:
        logs(200)
        sys.exit(f"{args}: {done.returncode}\n{done.stdout[-1500:]}{done.stderr[-1500:]}")
    return done.stdout


def logs(lines, since=""):
    for log in sorted((store / "service/logs").glob("*")):
        text = [l for l in log.read_text(errors="replace").splitlines() if l > since]
        print(f"--- {log.name}\n" + "\n".join(l[:300] for l in text[-lines:]), flush=True)


made = 0


def make(count):
    global made
    for _ in range(count):
        n, made = made, made + 1
        path = home / "sessions" / "2026" / f"{1 + n % 12:02}" / f"rollout-{n:05}.jsonl"
        path.parent.mkdir(parents=True, exist_ok=True)
        data = "".join(json.dumps({"n": n, "line": i, "text": f"{rng.getrandbits(400):x} the same words again and again"}) + "\n" for i in range(rng.randint(20, 300))).encode()
        path.write_bytes(data)
        expected[path] = data


def folded():
    try:
        return sum(os.path.exists(d.path + "/state.json") for d in os.scandir(store / "fs/sessions"))
    except FileNotFoundError:
        return 0


def waiting():
    """Deleted sessions that are not cleared yet."""
    try:
        return sum(1 for d in (store / "fs/deletions").glob("*.json") if (store / "fs/sessions" / d.stem).exists())
    except OSError:
        return -1


def originals():
    return sum(1 for _ in (store / "fs/snapshots").glob("*/native.jsonl"))


def pid():
    """The service, never 0: signal 9 to process 0 ends everything that runs here."""
    if windows:
        found = json.loads(run("fs", "service", "status", "--json", check=False)).get("daemon_pid")
    else:
        found = subprocess.run(["systemctl", "--user", "show", "-P", "MainPID", "com.codexfold.fs.service"], text=True, capture_output=True).stdout.strip()
    if not int(found or 0):
        logs(100)
        sys.exit(f"RESULT {label}: the service does not run")
    return int(found)


def readable(path):
    try:
        return path.read_bytes() == expected[path]
    except OSError:
        return False


def wait(what, check, limit):
    start = time.time()
    while time.time() - start < limit:
        if check():
            return time.time() - start
        time.sleep(0.1)
    print(f"RESULT {label}: {what} NOT within {limit} s", flush=True)
    logs(150)
    sys.exit(1)


if windows:
    subprocess.run(["setx", "CODEXFOLD_STARTUP_PROFILE", "1"], capture_output=True)
else:
    subprocess.run(["systemctl", "--user", "set-environment", "CODEXFOLD_STARTUP_PROFILE=1"])
(home / "archived_sessions").mkdir(parents=True)
make(120)
run("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval=2s", "--enrollment-stable-for=1s", *extra)
run("fs", "namespace", "activate", "--apply")
took = wait("the first files folded", lambda: folded() >= 120 and originals() == 0, 900)
print(f"RESULT {label}: 120 files folded and cleaned up after {took:.0f} s", flush=True)
old = next(iter(expected))
first, every = [], []
for n in range(kills):
    make(new)
    at = folded()
    wait("new files folded", lambda: folded() >= at + rng.randint(3, 12), 120)
    time.sleep(rng.random() * 4)
    gone = []
    if delete:
        wait("everything folded", lambda: folded() - waiting() >= len(expected) and originals() == 0, 400)
        gone = [p for p in expected if p != old][:delete]
        begin = time.time()
        for path in gone:
            path.unlink()
            del expected[path]
        print(f"RESULT {label}: {len(gone)} deleted in {time.time() - begin:.1f} s, {waiting()} wait to be cleared", flush=True)
    victim, state = pid(), f"{folded() - at} of {new} new ones folded, {originals()} originals left"
    since = time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime())
    if windows:
        subprocess.run(["taskkill", "/F", "/PID", str(victim)], capture_output=True)
    else:
        os.kill(victim, 9)
    start = time.time()
    time.sleep(0.3)
    wait("an old file read", lambda: readable(old), 400)
    first.append(time.time() - start)
    left = list(expected)
    while left and time.time() - start < 400:
        left = [p for p in left if not readable(p)]
    every.append(time.time() - start)
    back = [str(p) for p in gone if p.exists()]
    if delete:
        began, slow, left_over = time.time(), 0, waiting()
        while waiting() > 0 and time.time() - began < 600:
            t = time.time(); readable(old); slow = max(slow, time.time() - t); time.sleep(0.2)
        print(f"RESULT {label}: {left_over} still waited when all could be read, cleared {time.time() - began:.0f} s later; an open took {slow:.2f} s at most meanwhile; {len(back)} deleted files are back {back[:2]}", flush=True)
    print(f"RESULT {label}: kill {n + 1} with {state}: the first file after {first[-1]:.1f} s, all after {every[-1]:.1f} s, never {len(left)}", flush=True)
    if every[-1] > 8 or n == 0:
        logs(60, since)
middle = lambda v: sorted(v)[len(v) // 2]
print(f"RESULT {label}: MEDIAN first {middle(first):.1f} s, all {middle(every):.1f} s; MOST first {max(first):.1f} s, all {max(every):.1f} s", flush=True)
