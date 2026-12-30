"""Time the background passes on made-up files on a disposable Windows runner."""
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import random
import re
import subprocess
import sys
import tempfile
import threading
import time


def run(*args, timeout=600):
    return subprocess.check_output(args, timeout=timeout, text=True).strip()


def average_cpu(child):
    return float(run("pwsh", "-NoProfile", "-Command",
                     f"(Get-Process -Id {child.pid}).CPU.ToString([cultureinfo]::InvariantCulture)"))


def identity(path):
    assert not path.is_symlink() and not path.is_junction(), path
    info = path.stat()
    assert info.st_ino, path
    return info.st_dev, info.st_ino


def capture(directory, relative=None):
    folder_id = identity(directory)
    state = directory / "state.json"
    state_id = identity(state)
    data = state.read_bytes()
    if relative is None:
        parsed = json.loads(data)
        assert parsed["session_id"] == directory.name
        active = Path(parsed.get("backing_path") or parsed["delta_path"])
        assert active.parent.samefile(directory)
        relative = Path(active.name)
        assert len(relative.parts) == 1
    payload = directory / relative
    return (relative, folder_id, state_id, hashlib.sha256(data).hexdigest(),
            identity(payload), hashlib.sha256(payload.read_bytes()).hexdigest())


def classify(line):
    if "UNPROVED id=" in line:
        raise AssertionError(line)
    publication = re.search(r"CONFIRMED kind=(\w+) id=(\S+) .*proof=verified primary=current", line)
    if publication:
        with checks_lock:
            publications[publication[1]] += 1
    match = re.search(r"RECHECK id=(\S+) kind=(\S+) missing=(\w+)", line)
    if not match:
        return
    name, kind, missing = match.groups()
    prior = snapshots.get(name)
    assert missing == "true" and prior is not None, line
    old = root / "sessions" / name
    try:
        old.lstat()
    except FileNotFoundError:
        pass
    else:
        raise AssertionError(f"session directory still present for {name}")
    candidates = [p for p in (root / "retired").glob(name + "-*")
                  if p.name[len(name)+1:].isdecimal()]
    assert len(candidates) == 1, (line, candidates)
    assert capture(candidates[0], prior[0]) == prior, f"different state or data under {candidates[0].name}"
    print("MOVED", name, kind, "same directory, state and payload IDs and both digests", candidates[0].name)
    with checks_lock:
        moves[kind] += 1


def log(process, n, completed, totals):
    for raw in process.stdout:
        line = raw.strip()
        if line.startswith("WORK "):
            totals["child_cpu_us"] += int(re.search(r"cpu=(\d+)", line)[1])
            continue
        if line.startswith("CYCLE "):
            totals["rounds"] += 1
            totals["retired"] += int(re.search(r"retired=(\d+)", line)[1])
            if totals["retired"] == n and "deferred=false" in line and "err=<nil>" in line:
                completed.set()
        if line:
            print("SERVICE", line[:800])
            try:
                classify(line)
            except BaseException as exc:
                print("UNEXPLAINED service diagnostic", repr(exc))
                failed.set()
                if process.poll() is None:
                    process.terminate()
                return


def restore():
    for directory in (root / "sessions").iterdir():
        if directory.is_dir():
            snapshots[directory.name] = capture(directory)
    print("BASELINE captured identities and digests", len(snapshots))
    assert len(snapshots) == size
    began = time.monotonic()
    before = average_cpu(service)
    proc = subprocess.Popen([binary, "fs", "restore-all", "--apply"], stdout=subprocess.PIPE,
                            stderr=subprocess.STDOUT, text=True, errors="replace")
    records = {}
    output = []
    for raw in proc.stdout:
        line = raw.strip()
        try:
            if failed.is_set():
                raise AssertionError("service reported an unexplained error")
            classify(line)
        except BaseException:
            if proc.poll() is None:
                proc.terminate()
            proc.wait(timeout=30)
            raise
        match = re.match(r"(BENCH|SCAN|CHILD) pid=(\d+)", line)
        if not match:
            print("RESTORE", line[:600])
            output.append(line)
            continue
        kind, pid = match.groups()
        if kind == "CHILD":
            records[pid] = {}
        row = records[pid]
        fields = {key: int(value) for key, value in re.findall(r"(\w+)=(\d+)", line) if key != "pid"}
        if kind == "CHILD":
            row["child"] = fields["us"]
            row["cpu"] = fields["cpu"]
            row["ok"] = int("ok=true" in line)
            row["scans"] = 0
            row["scan"] = 0
        elif kind == "SCAN":
            row["scans"] += 1
            row["scan"] += fields["us"]
        else:
            row.update(fields)
            row["held"] = sum(row.get(k, 0) for k in ("discover","route","health","open","lease","assess","copy"))
            row["process"] = row["child"] - row["total"]
            row["elapsed"] = round((time.monotonic()-began)*1e6)
            if len(all_rows) < 2 or len(all_rows) % 25 == 0 or not row["ok"]:
                print("ROW", len(all_rows)+1, row)
            all_rows.append(row)
            del records[pid]
    code = proc.wait(timeout=60)
    elapsed = time.monotonic() - began
    after = average_cpu(service)
    print("RESULT restore seconds", round(elapsed,3), "service CPU s", round(after-before,3),
          "files",size, "attempts",len(all_rows), "unfinished",len(records))
    successful = [r for r in all_rows if r["ok"]]
    print("RESULT successful", len(successful), "sum of scans", sum(r["scans"] for r in successful))
    print("RESULT verified concurrent moves", dict(moves))
    if successful:
        for key in successful[0]:
            xs = sorted(r[key] for r in successful if key in r)
            if key in ("elapsed","scans","ok"):
                continue
            print("TIMING", key, "total_s", round(sum(xs)/1e6,3),
                  "ms p50/p95/max", [round(xs[int((len(xs)-1)*p)]/1e3,2) for p in (.5,.95,1)])
    if failed.is_set() or code or not {"failed=0","managed_left=0","ready_to_deactivate=true"} <= set(" ".join(output).split()):
        raise AssertionError("incomplete restore")


def serve(interval):
    p = subprocess.Popen([binary, "fs", "serve", "--apply", "--canonical-namespace",
                          "--mount", home / "fold-fs", "--native-root", home / "fold-native",
                          "--enrollment-interval", interval, "--enrollment-stable-for", "1m"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    p.log_thread = threading.Thread(target=log, args=(p, size, complete, costs), daemon=True)
    p.log_thread.start()
    try:
        for attempt in range(900):
            if p.poll() is not None:
                raise RuntimeError("service exited unexpectedly")
            try:
                if (home / "fold-fs/.codexfold-health").read_bytes():
                    return p
            except OSError:
                pass
            time.sleep(.1)
        raise TimeoutError("mount")
    except BaseException:
        stop(p)
        raise


def stop(process):
    if process.poll() is None:
        process.terminate()
    process.wait(timeout=30)
    process.log_thread.join(timeout=10)
    assert not failed.is_set() and not process.log_thread.is_alive()


def verify(path):
    if path.read_bytes() != files[path]:
        raise AssertionError(f"different bytes for {path.name}")


def compare():
    assert {p.name for p in folder.iterdir()} == {p.name for p in files}
    for path in files:
        verify(path)


if os.name != "nt" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
    raise SystemExit("GitHub hosted Windows runners only.")
size = int(os.environ["FILES"])
assert 10 <= size <= 1000
binary = Path(sys.argv[1]).resolve(strict=True)
home = Path(tempfile.mkdtemp(prefix="pace-"))
os.environ["CODEX_HOME"] = str(home)
folder = home / "sessions/2026/01/02"
folder.mkdir(parents=True)
(home / "archived_sessions").mkdir()
complete = threading.Event()
costs = Counter()
all_rows = []
root = home / "fold-store/fs"
snapshots = {}
moves = Counter()
publications = Counter()
checks_lock = threading.Lock()
failed = threading.Event()
rng = random.Random(7)
files = {}
for i in range(size):
    path = folder / f"{i:04d}.jsonl"
    files[path] = b"".join(b'{"n":"%s"}\n' % rng.randbytes(200).hex().encode()
                           for _ in range(rng.randint(5, 90)))
    path.write_bytes(files[path])
    os.utime(path, (time.time() - 9000,) * 2)
first = serve("0s")
try:
    print(run(binary, "fs", "namespace", "activate", "--apply")[-240:])
    compare()
finally:
    stop(first)
times = []
reader = random.Random(1)
paths = list(files)
started = time.monotonic()
service = serve("5m")
try:
    while not complete.wait(.4):
        if service.poll() is not None:
            raise RuntimeError("service exited")
        if time.monotonic() - started > 5700:
            print("deadline without complete cleanup", dict(costs))
            break
        t = time.monotonic()
        verify(reader.choice(paths))
        times.append((time.monotonic() - t) * 1000)
    seconds = time.monotonic() - started
    cpu = average_cpu(service) + costs["child_cpu_us"] / 1e6
    times.sort()
    print("RESULT seconds", round(seconds, 1), "observed CPU %", round(100 * cpu / seconds, 1),
          "reads", len(times), "p50/p99/max ms", [round(times[int((len(times)-1)*p)], 1) for p in (.5, .99, 1)])
    print("COSTS", dict(costs))
    compare()
    print("RESULT all files on mount", len(files))
    print("RESULT confirmed concurrent publications", dict(publications))
    if not complete.is_set():
        raise TimeoutError("cleanup incomplete")
    restore()
    compare()
    print("RESULT verified all mounted files after restore", len(files))
finally:
    stop(service)
print(run(binary, "fs", "namespace", "deactivate", "--apply")[-240:])
assert all(not (home / name).is_symlink() and not (home / name).is_junction() for name in ("sessions","archived_sessions"))
compare()
print("RESULT all ordinary files", len(files))
print("RESULT final publications", dict(publications), "verified moves", dict(moves))
