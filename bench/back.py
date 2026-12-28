#!/usr/bin/env python3
"""How long turning every folded file back takes.

back.py CODEXFOLD LABEL ROUNDS FILES [install argument ...]   (Linux and Windows)
With DELETE=n in the environment, n more files are folded and deleted right before each round.
In every second round the files are turned back while their originals are still being dropped."""
import json, os, random, re, subprocess, sys, tempfile, threading, time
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
run("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval=2s", "--enrollment-stable-for=1s", *extra)
run("fs", "namespace", "activate", "--apply")
stuck, wrong = set(), 0
for n in range(kills):
    make(new + delete - len(expected))
    alive = lambda: folded() - waiting()
    early = n % 2 == 1
    wait("everything folded", lambda: alive() >= len(expected) and (early or originals() == 0), 900)
    left_originals = originals()
    for path in list(expected)[:delete]:
        path.unlink()
        del expected[path]
    begin, done, back = time.time(), [], None
    worker = threading.Thread(target=lambda: done.append(subprocess.run([program, "fs", "restore-all", "--apply"], text=True, capture_output=True, errors="replace")))
    worker.start()
    while worker.is_alive():
        if back is None and alive() <= 0:
            back = time.time() - begin
        time.sleep(0.2)
    took = time.time() - begin
    for log in (store / "service/logs").glob("*"):
        stuck |= set(re.findall(r"retirement (file-\w+): acknowledged retirement managed checkpoint changed", log.read_text(errors="replace")))
    wrong += sum(not readable(p) for p in expected)
    print(f"RESULT {label}: round {n + 1}, {len(expected)} files, {delete} deleted, {left_originals} originals left: all back after {back or -1:.0f} s, restore-all {done[0].returncode} after {took:.0f} s; stuck so far {len(stuck)}, wrong so far {wrong} {(done[0].stdout + done[0].stderr).strip().splitlines()[-1:]}", flush=True)
    if done[0].returncode:
        logs(60)
        break
    run("fs", "restore-all", "--cancel")
run("fs", "restore-all", "--apply", check=False)
run("fs", "service", "stop", "--apply")
run("fs", "namespace", "deactivate", "--apply")
print(f"RESULT {label}: as ordinary folders {sum(not readable(p) for p in expected)} wrong of {len(expected)}", flush=True)
