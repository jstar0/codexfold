#!/usr/bin/env python3
"""Changes files at random while the Windows service is killed again and again.

fire.py CODEXFOLD LABEL SEED MINUTES [calm]   (calm: without a kill)"""
import collections, json, os, random, re, statistics, subprocess, sys, tempfile, threading, time
from pathlib import Path

program, label, seed, minutes = str(Path(sys.argv[1]).resolve()), sys.argv[2], int(sys.argv[3]), float(sys.argv[4])
home = Path(tempfile.mkdtemp()) / "codex"
os.environ["CODEX_HOME"] = str(home)
store, health = home / "fold-store", home / "fold-fs/.codexfold-health"
calm = "calm" in sys.argv[5:]
name = f"{label} seed {seed}{' calm' * calm}"
content, history, problems, away, revived = {}, {}, [], [], []
lock, killed = threading.Lock(), [0.0]
operations = cut = 0
start = time.time()


def run(*args, check=True, timeout=1500):
    done = subprocess.run([program, *args], text=True, capture_output=True, errors="replace", timeout=timeout)
    if check and done.returncode:
        logs()
        sys.exit(f"RESULT {name}: {args}: {done.returncode}\n{done.stdout[-1500:]}{done.stderr[-1500:]}")
    return done


def logs():
    for log in sorted((store / "service/logs").glob("*")):
        print(f"--- {log.name}\n" + "\n".join(l[:300] for l in log.read_text(errors="replace").splitlines()[-80:]), flush=True)


def serving():
    try:
        health.read_bytes()
        return True
    except OSError:
        return False


def wait_read(path, limit=400):
    """What the file holds, None if there is none. Only an answer of a mount that is there counts."""
    end = time.time() + limit
    while time.time() < end:
        kills = killed[0]
        if serving():
            try:
                data = path.read_bytes()
            except FileNotFoundError:
                data = None
            except OSError:
                time.sleep(0.2)
                continue
            if serving() and kills == killed[0]:
                return data
        time.sleep(0.1)
    problems.append(f"{path.name} cannot be read for {limit} s")
    return b"?"


def problem(path, text):
    with lock:
        problems.append(text)
        print(f"PROBLEM {time.time() - start:.1f} s: {text}\n  kill {time.time() - killed[0]:.1f} s ago", flush=True)
        for when, what in history[path][-15:]:
            print(f"  {when - start:8.2f} {what}", flush=True)


def step(rng, mine):
    global operations, cut
    path = rng.choice(mine)
    old = content[path]
    kind = rng.choice(["append"] * 6 + ["overwrite", "truncate", "replace", "remove", "read", "read", "list"]) if old is not None else "create"
    new, added, patch, at = old, b"", b"", 0
    if kind == "append":
        added = rng.randbytes(rng.choice([80, 3000, 40_000]))
        new = old + added
    elif kind == "overwrite":
        at = rng.randrange(len(old) + 1)
        patch = rng.randbytes(rng.choice([1, 500, 20_000]))
        new = old[:at] + patch + old[at + len(patch):]
    elif kind == "truncate":
        new = old[:rng.randrange(len(old) + 1)]
    elif kind in ("replace", "create"):
        new = rng.choice([v for v in list(content.values()) if v][:20])[:60_000] + rng.randbytes(5000)
    elif kind == "remove":
        new = None
    began = time.time()
    history[path].append((began, f"{kind} {None if old is None else len(old)} -> {None if new is None else len(new)}"))
    try:
        if kind == "append":
            with open(path, "ab", buffering=0) as f:
                view = memoryview(added)
                while view:
                    view = view[f.write(view):]
                if rng.random() < 0.3:
                    os.fsync(f.fileno())
        elif kind == "overwrite":
            with open(path, "r+b", buffering=0) as f:
                f.seek(at)
                view = memoryview(patch)
                while view:
                    view = view[f.write(view):]
        elif kind == "truncate":
            with open(path, "r+b", buffering=0) as f:
                f.truncate(len(new))
        elif kind in ("replace", "create"):
            temporary = path.with_name(path.name + ".tmp")
            temporary.write_bytes(new)
            os.replace(temporary, path)
        elif kind == "remove":
            path.unlink()
        elif kind == "list":
            if path.name not in os.listdir(path.parent):
                problem(path, f"{path.name} is not in its folder")
        elif path.read_bytes() != old:
            problem(path, f"read {path.name}: wrong bytes")
        content[path] = new
        if kind == "remove":
            # The one known limit: the deletion is cut off by a kill in the same moment.
            now = wait_read(path)
            if now is not None:
                if now == old and began - 1 < killed[0]:
                    revived.append(path.name)
                    content[path] = now
                else:
                    problem(path, f"{path.name} is back after it was deleted")
    except OSError as error:
        history[path].append((time.time(), f"cut off: {error!r}"))
        with lock:
            cut += 1
        now = wait_read(path)
        fine = now == old or now == new
        if not fine and now is not None and kind == "append":
            fine = now.startswith(old) and new.startswith(now)
        if not fine and now is not None and kind == "overwrite":
            fine = len(now) in (len(old), len(new)) and any(now == (old[:at] + patch[:n] + old[at + n:]) for n in range(len(patch) + 1))
        if not fine:
            problem(path, f"{kind} of {path.name} cut off: {now is not None and len(now)} bytes, before {old and len(old)}, meant {new and len(new)}")
        content[path] = now
    with lock:
        operations += 1


def work(index, end):
    rng = random.Random(seed * 100 + index)
    mine = [p for n, p in enumerate(content) if n % 4 == index]
    try:
        while time.time() < end and not problems:
            step(rng, mine)
            time.sleep(rng.random() * 0.2)
    except Exception as error:  # noqa: BLE001
        problems.append(f"writer {index}: {error!r}")


def folded():
    return sum(1 for _ in (store / "fs/sessions").glob("*/state.json"))


rng = random.Random(seed)
common = [rng.randbytes(700).hex() + "\n" for _ in range(200)]
for n in range(200):
    path = home / "sessions" / "2026" / f"{1 + n % 12:02}" / f"rollout-{n:05}.jsonl"
    path.parent.mkdir(parents=True, exist_ok=True)
    data = "".join(rng.choice(common) for _ in range(rng.randint(5, 40))).encode()
    path.write_bytes(data)
    content[path], history[path] = data, []
(home / "archived_sessions").mkdir()
run("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval=2s", "--enrollment-stable-for=1s")
run("fs", "namespace", "activate", "--apply")
while not serving():
    time.sleep(0.2)
start = time.time()
end = start + minutes * 60
writers = [threading.Thread(target=work, args=(n, end), daemon=True) for n in range(4)]
for w in writers:
    w.start()
most = 0
while time.time() < end and any(w.is_alive() for w in writers):
    # Longer than 10 seconds, or the next start waits longer on purpose.
    time.sleep(11 + rng.random() * 25)
    most = max(most, folded())
    if os.name == "nt":
        victim = int(json.loads(run("fs", "service", "status", "--json", check=False).stdout or "{}").get("daemon_pid") or 0)
    else:
        victim = int(subprocess.run(["systemctl", "--user", "show", "-p", "MainPID", "--value", "com.codexfold.fs.service"], text=True, capture_output=True).stdout.strip() or 0)
    if calm or not victim or time.time() > end:
        continue
    killed[0] = begin = time.time()
    if os.name == "nt":
        subprocess.run(["taskkill", "/F", "/PID", str(victim)], capture_output=True)
    else:
        os.kill(victim, 9)
    time.sleep(0.5)
    while not serving() and time.time() - begin < 400:
        time.sleep(0.1)
    away.append(time.time() - begin)
    if away[-1] > 15:
        print(f"away for {away[-1]:.1f} s, {sum(1 for _ in (store / 'fs/deletions').glob('*.json'))} deletions", flush=True)
for w in writers:
    w.join(500)
if any(w.is_alive() for w in writers):
    problems.append("a program hangs")
for path, data in content.items():
    now = wait_read(path)
    if now != data:
        problem(path, f"end: {path.name} has {now and len(now)} bytes, expected {data and len(data)}")
print(f"RESULT {name}: {operations} operations, {len(away)} kills, {cut} cut off, files away {statistics.median(away or [0]):.1f} s in the median, {max(away or [0]):.1f} s at most, folded at most {most}, now {folded()}, back after a deletion that a kill cut off {len(revived)}, problems {len(problems)} {problems[:4]}", flush=True)
text = "\n".join(p.read_text(errors="replace") for p in (store / "service/logs").glob("*") if p.is_file())
print(f"RESULT {name}: failed checksums {text.count('CRC check failed')}, failed pack builds {text.count('pack build')}, finished rounds {text.count('enrollment cycle sessions=')}, failed rounds {text.count('enrollment cycle failed')}, log {len(text)} bytes", flush=True)
for l in text.splitlines():
    if "CRC check failed" in l or "verification failed" in l: print("  ", l[:700], flush=True)
# Each different message once: names, paths and numbers left out.
seen, sample, holders, diagnoses = collections.Counter(), {}, collections.Counter(), collections.Counter()
for l in text.splitlines():
    if "failed" in l or "error" in l.lower():
        short = re.sub(r"^\d{4}[-/]\S+( [\d:.]+)?\s*", "", l)
        held = re.search(r"HELDBY pid \d+ since (\S+) (.*?) NOW (\S+)", short)
        if held:
            holders[held[2][:300]] += 1
            short = short[:held.start()]
        for found in re.findall(r"DIAG\[(.*?)\]", short):
            diagnoses[found[:400]] += 1
        still = re.search(r"STILL .*?(?= DIAG|$)", short)
        if still:
            print(f"MESSAGE STILL WRONG {l[:3000]}", flush=True)
        short = re.sub(r" DIAG\[.*", "", short)
        short = re.sub(r"[A-Za-z]:\\[^\s:\"]*|/[^\s:\"]+/[^\s:\"]*", "PATH", short)
        short = re.sub(r"file-\w+|\b[0-9a-f]{16,}\b", "ID", short)
        short = re.sub(r"\d+", "N", short)
        seen[short[:400]] += 1
        sample.setdefault(short[:400], l[:900])
for what, times in diagnoses.most_common(20):
    print(f"MESSAGE diagnosis {times} x {what}", flush=True)
for who, times in holders.most_common(12):
    print(f"MESSAGE holder {times} x {who}", flush=True)
for short, times in seen.most_common(40):
    print(f"MESSAGE {times:5} x {short}\n        first: {sample[short]}", flush=True)
if "quiet" in sys.argv[5:]:
    # With nothing running: pack what is not packed, then read everything.
    run("fs", "service", "stop", "--apply")
    for command in (["pack", "build", "--store", str(store)], ["pack", "doctor", "--store", str(store)], ["doctor", "--store", str(store)]):
        quiet = run(*command, check=False)
        print(f"RESULT {name}: nothing running, {command[:2]}: {quiet.returncode} {(quiet.stdout + quiet.stderr).strip()[-300:]!r}", flush=True)
    run("fs", "service", "start", "--apply")
    while not serving():
        time.sleep(0.2)
began = time.time()
done = run("fs", "restore-all", "--apply", check=False)
print(f"RESULT {name}: restore-all {done.returncode} after {time.time() - began:.0f} s {(done.stdout + done.stderr).strip().splitlines()[-1:]}", flush=True)
run("fs", "service", "stop", "--apply")
run("fs", "namespace", "deactivate", "--apply")
wrong = [p.name for p, data in content.items() if (p.read_bytes() if p.exists() else None) != data]
print(f"RESULT {name}: turned off, different files: {len(wrong)} {wrong[:5]}", flush=True)
if problems or wrong or done.returncode:
    logs()
    sys.exit(1)
