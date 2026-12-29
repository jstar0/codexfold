"""Time the background passes on made-up files on a disposable Windows runner."""
from collections import Counter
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


def log(process, n, completed, totals):
    for raw in process.stdout:
        line = raw.strip()
        child = re.fullmatch(r"CHILD (\S+) ms=(\d+) cpu_us=(\d+)", line)
        if child:
            totals[child[1] + "_ms"] += int(child[2])
            totals["child_cpu_us"] += int(child[3])
            continue
        cost = re.match(r"COST (\w+) ms=(\d+)", line)
        if cost:
            totals[cost[1] + "_ms"] += int(cost[2])
            if cost[1] != "cycle":
                continue
            totals["rounds"] += 1
            totals["retired"] += int(re.search(r"retired=(\d+)", line)[1])
            print("cumulative", dict(totals))
            if totals["retired"] == n and "deferred=false" in line and "err=<nil>" in line:
                completed.set()
        if line and line != "COST begin":
            print(line[:750])


def serve(interval):
    p = subprocess.Popen([binary, "fs", "serve", "--apply", "--canonical-namespace",
                          "--mount", home / "fold-fs", "--native-root", home / "fold-native",
                          "--enrollment-interval", interval, "--enrollment-stable-for", "1m"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    threading.Thread(target=log, args=(p, size, complete, costs), daemon=True).start()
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
        if time.monotonic() - started > 3300:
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
    print(run(binary, "fs", "restore-all", "--apply", timeout=900)[-330:])
    compare()
finally:
    stop(service)
print(run(binary, "fs", "namespace", "deactivate", "--apply")[-240:])
assert not (home / "sessions").is_symlink()
compare()
print("RESULT all ordinary files", len(files))
if not complete.is_set():
    raise TimeoutError("cleanup incomplete")
