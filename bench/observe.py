"""Observe real reader leases, cleanup and a pending batch on a disposable runner."""
from datetime import datetime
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

def log(process):
    for raw in process.stdout:
        line = raw.strip()
        print(line[:650])
        if line.startswith(("FOLD ", "HELD ", "RECLAIM ", "UNHELD ", "enrollment cycle failed:")):
            trace.append(line)


def serve(interval):
    p = subprocess.Popen([binary, "fs", "serve", "--apply", "--canonical-namespace",
                          "--mount", home / "fold-fs", "--native-root", home / "fold-native",
                          "--enrollment-interval", interval, "--enrollment-stable-for", "1s"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    threading.Thread(target=log, args=(p,), daemon=True).start()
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
size = 21
mode = os.environ["MODE"]
assert mode in ("reference", "released", "busy-again", "change-policy")
binary = Path(sys.argv[1]).resolve(strict=True)
home = Path(tempfile.mkdtemp(prefix="pace-"))
os.environ["CODEX_HOME"] = str(home)
folder = home / "sessions/2026/01/02"
folder.mkdir(parents=True)
(home / "archived_sessions").mkdir()
trace = []
rng = random.Random(7)
files = {}
for i in range(size):
    path = folder / f"{i:04d}.jsonl"
    files[path] = b"".join(b'{"n":"%s"}\n' % rng.randbytes(200).hex().encode()
                           for _ in range(rng.randint(5, 90)))
    path.write_bytes(files[path])
    os.utime(path, (time.time() - 9000,) * 2)
def prepare():
    print(run(binary, "fs", "namespace", "activate", "--apply")[-240:])
    plan = (binary, "fs", "enroll", "plan", "--canonical-namespace", "--stable-for", "1s", "--batch-size", "10")
    print("first observation", run(*plan, "--record-observations"))
    time.sleep(2)
    ready = run(*plan)
    print("before service start", ready)
    assert "selected=10 " in ready and "observations=21" in ready, ready
    assert not list((home / "fold-store/fs/sessions").glob("*/state.json"))
    assert not trace
    compare()

def enable(enabled, batch=0):
    policy = home / "fold-store/enrollment/policy.json"
    temporary = policy.with_suffix(".tmp")
    temporary.write_text(json.dumps(dict(version=1, enabled=enabled, interval="5m", stable_for="1s",
                                         archived_only=False, batch_size=batch)), encoding="utf-8")
    temporary.replace(policy)
    if not enabled:
        for _ in range(200):
            try:
                if json.loads((policy.parent / "status.json").read_bytes())["phase"] == "disabled":
                    return
            except (FileNotFoundError, PermissionError):
                pass
            time.sleep(.1)
        raise TimeoutError("disabling automatic enrollment")

def observe():
    end = time.monotonic() + 130
    path = home / "fold-store/enrollment/status.json"
    previous = None
    found = []
    while time.monotonic() < end:
        if service.poll() is not None:
            raise RuntimeError("service exited")
        time.sleep(.1)
        try:
            data = json.loads(path.read_text(encoding="utf-8"))
        except (FileNotFoundError, PermissionError):
            continue
        phase = data["phase"]
        if any(x.startswith("FOLD applied=0") for x in trace):
            raise AssertionError("expected the eligible batch to fold")
        if data.get("last_error") or any(x.startswith("enrollment cycle failed:") for x in trace):
            raise AssertionError("service reported a failure")
        next_at = data.get("next_check_at")
        if phase not in ("waiting-reclaim", "idle") or not next_at or not data["waiting_known"] or not data.get("managed_count"):
            continue
        delay = (datetime.fromisoformat(next_at.replace("Z", "+00:00")) -
                 datetime.fromisoformat(data["updated_at"].replace("Z", "+00:00"))).total_seconds()
        if previous == next_at:
            continue
        previous = next_at
        counts = (data["managed_count"], data["waiting_count"])
        print("OBSERVED t=%.2fs %s managed/waiting=%s next=%.2fs" %
              (time.monotonic()-started, phase, counts, delay))
        found.append((phase, counts, delay))
        if len(found) == 1:
            assert phase == "waiting-reclaim" and counts == (10, size-10), found
            if mode == "reference":
                assert 297 < delay <= 301, found
                break
            assert 4 <= delay < 290, found
            if mode == "change-policy":
                print("Changing to a user-selected batch before the retry")
                enable(True, 2)
        elif len(found) == 2:
            assert counts == (10, size-10), found
            if mode == "change-policy":
                assert phase == "idle" and 297 < delay <= 301, found
                time.sleep(found[0][2] + 1)
                assert service.poll() is None
                assert not any(x.startswith("RECLAIM i=2") for x in trace), trace
                print("No second cleanup or new batch at the old retry time")
                break
            if mode == "busy-again":
                assert phase == "waiting-reclaim" and 297 < delay <= 301, found
                break
            assert phase == "idle" and 4 <= delay < 290, found
        elif len(found) == 3:
            assert phase == "idle" and counts[0] > 10 and counts[0]+counts[1] == size, found
            break
    else:
        raise TimeoutError(str(found))
    time.sleep(.25)
    folds = [x for x in trace if x.startswith("FOLD ")]
    held = [x for x in trace if x.startswith("HELD ")]
    assert len(held) == int(os.environ["HELD_READERS"]), trace
    assert len(folds) == (2 if mode == "released" else 1), trace
    assert "applied=10 retired=10 deferred_native=0 deferred_maintenance=true" in folds[0]
    if mode == "released":
        assert any(x.startswith("UNHELD i=2 err=<nil>") for x in trace)
        assert "deferred_maintenance=false" in folds[1]
    print("PASS", mode, len(folds), "batches", len(held), "real reader refusals")


started = time.monotonic()
service = serve("0s")
error = None
try:
    prepare()
    enable(True)
    try:
        observe()
    except Exception as e:
        error = e
    enable(False)
    compare()
    print("RESULT all files on mount", len(files))
    restored = run(binary, "fs", "restore-all", "--apply", timeout=180)
    print(restored[-330:])
    assert {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split())
    compare()
finally:
    stop(service)
print(run(binary, "fs", "namespace", "deactivate", "--apply")[-240:])
assert not (home / "sessions").is_symlink()
assert not getattr(os.path, "isjunction", lambda _: False)(home / "sessions")
compare()
print("RESULT all ordinary files", len(files))
if error:
    raise error



