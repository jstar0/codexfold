#!/usr/bin/env python3
"""Finishes sessions that main leaves stuck.   stuck.py CODEXFOLD LABEL FILES   (Linux and Windows)

A copy of main that waits right after the service agreed to a file makes the moment long enough to drop
the original in between. Main then has to leave those sessions stuck, and CODEXFOLD has to finish them."""
import json, os, random, shutil, subprocess, sys, tempfile, time
from pathlib import Path

windows = os.name == "nt"
exe = ".exe" if windows else ""
tested, label, count = Path(sys.argv[1]).resolve(), sys.argv[2], int(sys.argv[3])
top = Path(tempfile.mkdtemp())
home, used = top / "codex", top / "used"
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
sessions = store / "fs/sessions"
expected, rng = {}, random.Random(7)


def build(name, wait):
    tree, out = top / f"tree-{name}", top / name
    subprocess.run(["git", "worktree", "add", "-f", "--detach", str(tree), "origin/main"], check=True, capture_output=True)
    if wait:
        file = tree / "internal/cli/fs_retirement_recovery.go"
        text = file.read_text(encoding="utf8")
        before = "\tif _, err := vfs.LoadSessionDeletion(store, transaction.SessionID); err == nil {\n\t\treturn plan, false, fmt"
        assert text.count(before) == 1
        file.write_text(text.replace(before, '\tif _, err := os.Stat(filepath.Join(store, "wait")); err == nil {\n\t\tif _, err := os.Stat(filepath.Join(transaction.Directory, "retire.ack.json")); err == nil {\n\t\t\treturn plan, false, nil\n\t\t}\n\t}\n' + before), encoding="utf8", newline="\n")
    subprocess.run(["go", "build", "-o", str(out / f"codexfold{exe}"), "./cmd/codexfold"], cwd=tree, check=True)
    if windows:
        subprocess.run(["go", "build", "-ldflags=-H=windowsgui", "-o", str(out / "codexfold-service.exe"), "./cmd/codexfold-service"], cwd=tree, check=True)
    return out


def use(folder):
    used.mkdir(exist_ok=True)
    for name in [f"codexfold{exe}"] + ["codexfold-service.exe"] * windows:
        for _ in range(50):
            try:
                (used / name).unlink(missing_ok=True)
                shutil.copy2(folder / name, used / name)
                break
            except PermissionError:
                time.sleep(0.2)
        else:
            sys.exit(f"RESULT {label}: {name} stays in use")


def run(*args, check=True):
    done = subprocess.run([str(used / f"codexfold{exe}"), *args], text=True, capture_output=True, errors="replace")
    if check and done.returncode:
        logs(100)
        sys.exit(f"RESULT {label}: {args}: {done.returncode}\n{done.stdout[-1500:]}{done.stderr[-1500:]}")
    return done


def logs(lines):
    for log in sorted((store / "service/logs").glob("*")):
        print(f"--- {log.name}\n" + "\n".join(l[:300] for l in log.read_text(errors="replace").splitlines()[-lines:]), flush=True)


def said(words):
    return sum(l.count(words) for log in (store / "service/logs").glob("*") for l in log.read_text(errors="replace").splitlines())


def state(folder):
    return json.loads((folder / "state.json").read_text())


def pending():
    return sorted(d.name for d in sessions.iterdir() if (d / "retire.request.json").exists())


def wrong():
    bad = []
    for path, data in expected.items():
        try:
            if path.read_bytes() != data:
                bad.append(path.name)
        except OSError as problem:
            bad.append(f"{path.name}: {problem}")
    return bad


def wait(what, check, limit):
    start = time.time()
    while time.time() - start < limit:
        if check():
            return time.time() - start
        time.sleep(0.05)
    print(f"RESULT {label}: {what} NOT within {limit} s", flush=True)
    logs(150)
    sys.exit(1)


def swap(folder):
    run("fs", "service", "stop", "--apply")
    use(folder)
    run("fs", "service", "start", "--apply")


main, waiting = build("main", False), build("waiting", True)
use(waiting)
(home / "archived_sessions").mkdir(parents=True)
run("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval=2s", "--enrollment-stable-for=1s")
run("fs", "namespace", "activate", "--apply")
(store / "wait").touch()
for n in range(count):
    path = home / "sessions/2026/01" / f"rollout-{n:05}.jsonl"
    path.parent.mkdir(parents=True, exist_ok=True)
    expected[path] = "".join(json.dumps({"n": n, "line": i, "text": f"{rng.getrandbits(400):x} the same words again"}) + "\n" for i in range(rng.randint(20, 300))).encode()
    path.write_bytes(expected[path])
wait("everything folded", lambda: sessions.exists() and sum((d / "state.json").exists() for d in sessions.iterdir()) >= count, 600)
chosen = [d.name for d in sessions.iterdir() if (d / "state.json").is_file() and state(d)["native_snapshot"].get("path")][:12]
children = [subprocess.Popen([str(used / f"codexfold{exe}"), "fs", "rollback", s, "--canonical-namespace", "--apply"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) for s in chosen]
dropped = []
end = time.time() + 120
while time.time() < end and any(c.poll() is None for c in children):
    for s in chosen:
        if s not in dropped and (sessions / s / "retire.ack.json").exists() and not run("fs", "retire-native", s, "--apply", check=False).returncode:
            dropped.append(s)
    time.sleep(0.05)
for c in children:
    c.wait()
left = pending()
print(f"RESULT {label}: {len(chosen)} chosen, originals of {len(dropped)} dropped after the service agreed, {len(left)} not finished, wrong {wrong()}", flush=True)
by_route = {}
for s in left:
    request = json.loads((sessions / s / "retire.request.json").read_text())
    by_route[s] = home / request["route"].lstrip("/")
stuck = [s for s in left if s in dropped]
if len(stuck) < 4:
    logs(100)
    sys.exit(f"RESULT {label}: too few sessions got stuck")
swap(main)
(store / "wait").unlink()
time.sleep(40)
left = pending()
print(f"RESULT {label}: main left {len(left)} stuck, said so {said('acknowledged retirement managed checkpoint changed')} times, wrong {wrong()}", flush=True)
# Codex goes on with one file and something else changes another from the start.
grown, changed = by_route[stuck[0]], by_route[stuck[1]]
with open(grown, "ab") as f:
    f.write(b'{"more": true}\n')
expected[grown] += b'{"more": true}\n'
right = expected[changed]
expected[changed] = b"X" + right[1:]
with open(changed, "r+b") as f:
    f.write(b"X")
swap(tested)
took = wait("all but one finished", lambda: len(pending()) <= 1, 120)
time.sleep(20)
print(f"RESULT {label}: this branch finished all but {len(pending())} after {took:.0f} s, the one left is the changed one: {pending() == [stuck[1]]}, said so {said('no longer begins with the bytes')} times, wrong {wrong()}", flush=True)
with open(changed, "r+b") as f:
    f.write(right[:1])
expected[changed] = right
wait("the last one finished", lambda: not pending(), 120)
done = run("fs", "restore-all", "--apply", check=False)
print(f"RESULT {label}: with its bytes back that one finished too, restore-all {done.returncode}, wrong {wrong()} {(done.stdout + done.stderr).strip().splitlines()[-1:]}", flush=True)
run("fs", "service", "stop", "--apply")
run("fs", "namespace", "deactivate", "--apply")
print(f"RESULT {label}: as ordinary folders wrong {wrong()} of {len(expected)}", flush=True)
