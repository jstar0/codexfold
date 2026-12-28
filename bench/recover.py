#!/usr/bin/env python3
"""How long files cannot be read after the service was killed in the middle of folding.

recover.py CODEXFOLD LABEL KILLS NEW_FILES [install argument ...]   (Linux and Windows)"""
import json, os, random, subprocess, sys, tempfile, time
from pathlib import Path

program, label, kills, new = str(Path(sys.argv[1]).resolve()), sys.argv[2], int(sys.argv[3]), int(sys.argv[4])
extra = sys.argv[5:]
windows = os.name == "nt"
home = Path(tempfile.mkdtemp(dir=os.environ.get("BENCH_DIR"))) / "codex"
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
rng = random.Random(7)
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


def make(count):
    for _ in range(count):
        n = len(expected)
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


def originals():
    return sum(1 for _ in (store / "fs/snapshots").glob("*/native.jsonl"))


def pid():
    try:
        return int(json.loads(run("fs", "service", "status", "--json", check=False)).get("daemon_pid") or 0)
    except ValueError:
        return 0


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
    print(f"RESULT {label}: kill {n + 1} with {state}: the first file after {first[-1]:.1f} s, all after {every[-1]:.1f} s, never {len(left)}", flush=True)
    if every[-1] > 8 or n == 0:
        logs(60, since)
middle = lambda v: sorted(v)[len(v) // 2]
print(f"RESULT {label}: MEDIAN first {middle(first):.1f} s, all {middle(every):.1f} s; MOST first {max(first):.1f} s, all {max(every):.1f} s", flush=True)
