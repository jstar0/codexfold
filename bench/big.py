#!/usr/bin/env python3
"""Turns large sessions back on a disk that is nearly full.   big.py CODEXFOLD LABEL FILES   (Linux)

A small file system of its own. There is room for only some of the files. The service and restore-all are
killed once each while files wait. Then there is room, and everything has to come back."""
import hashlib, json, os, random, re, signal, subprocess, sys, tempfile, threading, time
from pathlib import Path

program, label, count = str(Path(sys.argv[1]).resolve()), sys.argv[2], int(sys.argv[3])
GB, MB = 1 << 30, 1 << 20
top = Path(tempfile.mkdtemp())
disk = top / "disk"
disk.mkdir()
image = top / "image"
with open(image, "wb") as f:
    f.truncate(14 * GB)
for command in (["mkfs.ext4", "-q", "-m", "0", str(image)], ["sudo", "mount", "-o", "loop", str(image), str(disk)], ["sudo", "chown", str(os.getuid()), str(disk)]):
    subprocess.run(command, check=True)
home = disk / "codex"
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
sessions = store / "fs/sessions"
rng = random.Random(7)
expected = {}
begin = time.time()


def say(*what):
    print(f"RESULT {label}: {time.time() - begin:5.0f} s:", *what, flush=True)


def run(*args, check=True):
    done = subprocess.run([program, *args], text=True, capture_output=True, errors="replace")
    if check and done.returncode:
        logs(100)
        sys.exit(f"RESULT {label}: {args}: {done.returncode}\n{done.stdout[-1500:]}{done.stderr[-1500:]}")
    return done


def logs(lines):
    for log in sorted((store / "service/logs").glob("*")):
        print(f"--- {log.name}\n" + "\n".join(l[:300] for l in log.read_text(errors="replace").splitlines()[-lines:]), flush=True)


def free():
    s = os.statvfs(disk)
    return s.f_bavail * s.f_frsize


def wrong():
    bad = []
    for path, (size, digest) in expected.items():
        try:
            h, n = hashlib.sha256(), 0
            with open(path, "rb") as f:
                while data := f.read(MB):
                    h.update(data)
                    n += len(data)
            if (n, h.hexdigest()) != (size, digest):
                bad.append(f"{path.name}: {n} bytes of {size}")
        except OSError as problem:
            bad.append(f"{path.name}: {problem}")
    return bad


def left():
    return sum((d / "state.json").exists() for d in sessions.iterdir())


def waiting():
    return sum((d / "retire.request.json").exists() for d in sessions.iterdir())


def ours():
    """Every process of the tested program, with its command."""
    for p in Path("/proc").glob("[0-9]*"):
        try:
            if os.readlink(p / "exe") == program:
                yield p, (p / "cmdline").read_bytes().split(b"\0")
        except OSError:
            pass


class Watch:
    """The most memory, the least free space, and how long the service took for a file."""

    def __init__(self):
        self.memory, self.most, self.free, self.took, self.seen, self.on = 0, 0, free(), 0.0, {}, True
        self.parts = []
        self.thread = threading.Thread(target=self.look, daemon=True)
        self.thread.start()

    def look(self):
        while self.on:
            total, parts = 0, []
            for p, command in ours():
                try:
                    pss = int(re.search(r"^Pss:\s+(\d+)", (p / "smaps_rollup").read_text(), re.M)[1]) * 1024
                except (OSError, TypeError):
                    continue
                total += pss
                parts.append((pss // MB, b" ".join(command[1:3]).decode()))
            if total > self.memory:
                self.memory, self.parts = total, sorted(parts, reverse=True)
            self.most = max(self.most, sum(b"rollback" in c for _, c in ours()))
            self.free = min(self.free, free())
            now = time.time()
            present = {d.name for d in sessions.iterdir() if (d / "retire.request.json").exists()}
            for s in present:
                self.seen.setdefault(s, now)
            for s in [s for s in self.seen if s not in present]:
                self.took = max(self.took, now - self.seen.pop(s))
            time.sleep(0.05)

    def end(self):
        self.on = False
        self.thread.join()
        return f"most memory together {self.memory // MB} MB {self.parts[:4]}, up to {self.most} files at once, least free {self.free / GB:.2f} GB, longest wait for the service {self.took:.1f} s"


def restore(kill=None):
    watch = Watch()
    started = time.time()
    child = subprocess.Popen([program, "fs", "restore-all", "--apply"], text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, errors="replace")
    if kill:
        while child.poll() is None and not (waiting() and sum(b"rollback" in c for _, c in ours()) >= 3):
            time.sleep(0.005)
        if child.poll() is None:
            victims = [child.pid] if kill == "restore-all" else [int(p.name) for p, c in ours() if b"serve" in c]
            state = f"{waiting()} handed over, {sum(b'rollback' in c for _, c in ours())} commands running"
            for v in victims:
                os.kill(v, signal.SIGKILL)
            say(f"killed {kill} {len(victims)} time(s) with {state}")
        else:
            say(f"{kill} was NOT killed")
    text = child.communicate()[0]
    if kill == "restore-all":
        while any(b"rollback" in c for _, c in ours()):
            time.sleep(0.2)
        time.sleep(5)
    lines = [l for l in text.strip().splitlines() if l]
    reasons = {}
    for l in lines:
        for reason in ("free-space-reserve", "timed out", "transport endpoint", "not healthy", "pending"):
            reasons[reason] = reasons.get(reason, 0) + (reason in l)
    say(f"restore-all {child.returncode} after {time.time() - started:.0f} s, {left()} of {count} sessions left, wrong {wrong()}, {watch.end()}")
    for l in lines[:3]:
        print("   ", l[:700], flush=True)
    return child.returncode, text


subprocess.run(["systemctl", "--user", "set-environment", "CODEXFOLD_STARTUP_PROFILE=1"])
(home / "archived_sessions").mkdir(parents=True)
common = "".join(json.dumps({"line": i, "text": f"{rng.getrandbits(600):x}"}) + "\n" for i in range(4000)).encode()
sizes = [100 + i * 300 // (count - 1) for i in range(count)]
rng.shuffle(sizes)
for n, size in enumerate(sizes):
    path = home / "sessions/2026/01" / f"rollout-{n:05}.jsonl"
    path.parent.mkdir(parents=True, exist_ok=True)
    h, written = hashlib.sha256(), 0
    with open(path, "wb") as f:
        while written < size * MB:
            data = f'{{"n": {n}, "at": {written}, "new": "{rng.randbytes(20000).hex()}"}}\n'.encode() + common
            f.write(data)
            h.update(data)
            written += len(data)
    expected[path] = (written, h.hexdigest())
total = sum(s for s, _ in expected.values())
say(f"{count} files, {total // MB} MB, from {min(sizes)} to {max(sizes)} MB, free {free() / GB:.2f} GB")
run("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval=2s", "--enrollment-stable-for=1s")
run("fs", "namespace", "activate", "--apply")
end = time.time() + 900
while time.time() < end and not (sessions.exists() and left() >= count and not list((store / "fs/snapshots").glob("*/native.jsonl"))):
    time.sleep(0.5)
say(f"{left()} folded, originals left {len(list((store / 'fs/snapshots').glob('*/native.jsonl')))}, free {free() / GB:.2f} GB, wrong {wrong()}")
if left() < count:
    logs(100)
    sys.exit(1)
ballast = disk / "ballast"


def room(megabytes):
    """Leaves the 5 GB that CodexFold always keeps free, and this much more."""
    ballast.unlink(missing_ok=True)
    os.sync()
    take = free() - 5 * GB - megabytes * MB
    with open(ballast, "wb") as f:
        os.posix_fallocate(f.fileno(), 0, take)
    say(f"room for {(free() - 5 * GB) // MB} MB more than the reserve")


room(900)
restore("the service")
room(900)
restore("restore-all")
room(500)
code, text = restore()
named = len(set(re.findall(r"rollout-\d+\.jsonl: there is not enough room", text)))
say(f"with room for only some: named {named} of {left()} left, with the missing room as the reason")
if not code or not left():
    say("EVERYTHING FITTED, which proves nothing")
print(text[-2500:], flush=True)
ballast.unlink()
os.sync()
code, text = restore()
run("fs", "service", "stop", "--apply")
run("fs", "namespace", "deactivate", "--apply")
bad = wrong()
say(f"as ordinary folders: restore-all {code}, wrong {bad} of {count}, sessions left {left()}")
if code or bad or left():
    print(text[-3000:])
    logs(100)
    sys.exit(1)
