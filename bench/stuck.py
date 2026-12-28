#!/usr/bin/env python3
"""Finishes sessions that main leaves stuck.   stuck.py CODEXFOLD LABEL FILES paused|folded|moved   (Linux and Windows)

A copy of main that waits right after the service agreed to a file makes the moment long enough to drop
the original in between. "paused" keeps folding paused, as turning CodexFold off does. With "folded" it goes on,
and the ordinary files are folded again as new sessions while the old ones are stuck. Main then has to leave those sessions stuck, and CODEXFOLD has to finish them."""
import json, os, random, shutil, subprocess, sys, tempfile, time
from pathlib import Path

windows = os.name == "nt"
exe = ".exe" if windows else ""
tested, label, count = Path(sys.argv[1]).resolve().parent, sys.argv[2], int(sys.argv[3])
moved = sys.argv[4] == "moved"  # as paused, but one file is archived and one deleted
paused = sys.argv[4] == "paused" or moved
label += " " + sys.argv[4]
top = Path(tempfile.mkdtemp())
home, used = top / "codex", top / "used"
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
sessions = store / "fs/sessions"
expected, rng = {}, random.Random(7)
OLD = "62dbe6bd9fc813a"  # main right before #81, which keeps new sessions from getting stuck


def build(name, wait):
    tree, out = top / f"tree-{name}", top / name
    subprocess.run(["git", "worktree", "add", "-f", "--detach", str(tree), OLD], check=True, capture_output=True)
    if wait:
        file = tree / "internal/cli/fs_retirement_recovery.go"
        text = file.read_text(encoding="utf8")
        before = "\tif _, err := vfs.LoadSessionDeletion(store, transaction.SessionID); err == nil {\n\t\treturn plan, false, fmt"
        assert text.count(before) == 1
        file.write_text(text.replace(before, '\tif _, err := os.Stat(filepath.Join(store, "wait")); err == nil {\n\t\tif _, err := os.Stat(filepath.Join(transaction.Directory, "retire.ack.json")); err == nil {\n\t\t\treturn plan, false, nil\n\t\t}\n\t}\n' + before), encoding="utf8", newline="\n")
        text, before = file.read_text(encoding="utf8"), "\t\tplan.Acknowledged = true\n"
        assert text.count(before) == 1
        file.write_text(text.replace(before, before + '\t\tif _, err := os.Stat(filepath.Join(store, "wait")); err == nil {\n\t\t\treturn false, errors.New("waiting on purpose")\n\t\t}\n'), encoding="utf8", newline="\n")
        # The service leaves the originals alone meanwhile: this script drops them.
        file = tree / "internal/cli/fs_enroll.go"
        text = file.read_text(encoding="utf8")
        before = "if !retireNative ||"
        assert text.count(before) == 1
        file.write_text(text.replace(before, 'if _, err := os.Stat(filepath.Join(store, "wait")); err == nil || !retireNative ||'), encoding="utf8", newline="\n")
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


def folded():
    return sum((d / "state.json").exists() for d in sessions.glob("file-*"))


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


# main is what it was before #81.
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
wait("everything folded", lambda: sum((d / "state.json").exists() for d in sessions.glob("file-*")) >= count, 300)
time.sleep(15)
if paused:
    (store / "fs/restore-all.json").write_text('{"started_at": "2026-01-01T00:00:00Z"}')
chosen, answers, dropped = sorted(d.name for d in sessions.glob("file-*"))[:10], {}, []
children = {}
end = time.time() + 180
while time.time() < end and len(dropped) < len(chosen):
    for s in chosen:
        d = sessions / s
        if s in dropped:
            continue
        if (d / "retire.ack.json").exists():
            done = run("fs", "retire-native", s, "--apply", check=False)
            if done.returncode == 0:
                dropped.append(s)
            else:
                answers[(done.stdout + done.stderr).strip()[-200:]] = s
        elif not (d / "retire.request.json").exists() and (s not in children or children[s].poll() is not None):
            if s in children:
                answers[children[s].stderr.read().strip()[-200:]] = s
            children[s] = subprocess.Popen([str(used / f"codexfold{exe}"), "fs", "rollback", s, "--canonical-namespace", "--apply"], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True, errors="replace")
    time.sleep(0.1)
for c in children.values():
    c.wait()
print("answers:", *answers, sep="\n  ", flush=True)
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
print(f"RESULT {label}: main before the fix left {len(left)} stuck, said so {said('acknowledged retirement managed checkpoint changed')} times, wrong {wrong()}", flush=True)
# Codex goes on with one file.
grown, changed = by_route[stuck[0]], by_route[stuck[1]]
with open(grown, "ab") as f:
    f.write(b'{"more": true}\n')
expected[grown] += b'{"more": true}\n'
if moved:
    archived, deleted = by_route[stuck[2]], by_route[stuck[3]]
    now = home / "archived_sessions" / archived.name
    archived.rename(now)
    expected[now] = expected.pop(archived)
    gone = expected.pop(deleted)
    deleted.unlink()
    swap(tested)
    wait("all but two finished", lambda: len(pending()) <= 2, 120)
    time.sleep(30)
    print(f"RESULT {label}: archived finished {stuck[2] not in pending()}, deleted finished {stuck[3] not in pending()}, others left {len(set(pending()) - set(stuck[2:4]))}, wrong {wrong()}", flush=True)
    done = run("fs", "restore-all", "--apply", check=False)
    print(f"RESULT {label}: restore-all {done.returncode}: {(done.stdout + done.stderr).strip()[-900:]}", flush=True)
    for s in pending():
        # The way out: write the file where it was.
        out = by_route[s]
        done = run("materialize", s, "--to", str(out), check=False)
        same = out.exists() and out.read_bytes() in (gone, expected.get(now))
        print(f"RESULT {label}: written back to its place: {done.returncode} {same} {(done.stdout + done.stderr).strip()[-300:]}", flush=True)
        expected[out] = out.read_bytes() if out.exists() else b""
    try:
        wait("the rest finished", lambda: not pending(), 90)
    except SystemExit:
        pass
elif paused:
    # Something else changes another from the start. That one has to stay as it is.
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
else:
    swap(tested)
    time.sleep(30)
    print(f"RESULT {label}: while the files are folded again, {len(pending())} are left alone, said so {said('the ordinary file cannot be checked')} times, wrong {wrong()}", flush=True)
done = run("fs", "restore-all", "--apply", check=False)
print(f"RESULT {label}: restore-all {done.returncode}, {len(pending())} not finished, {folded()} sessions left, wrong {wrong()} {(done.stdout + done.stderr).strip().splitlines()[-1:]}", flush=True)
run("fs", "service", "stop", "--apply")
run("fs", "namespace", "deactivate", "--apply")
print(f"RESULT {label}: as ordinary folders wrong {wrong()} of {len(expected)}", flush=True)
