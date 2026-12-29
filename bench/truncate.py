"""One generated file, one operation. Only runs on a disposable hosted runner."""
import hashlib
import os
from pathlib import Path
import random
import subprocess
import sys
import tempfile
import threading
import time

if os.name != "nt" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
    raise SystemExit("Only for hosted Windows runners")

binary = Path(sys.argv[1]).resolve(strict=True)
old = random.Random(501).randbytes(82111)
new = old[:81486]


def describe(data):
    return f"{len(data)} bytes {hashlib.sha256(data).hexdigest()[:16]}"


def wait_until(check):
    until = time.monotonic() + 65
    while time.monotonic() < until:
        try:
            if check():
                return
        except (FileNotFoundError, PermissionError, OSError):
            pass
        time.sleep(.05)
    raise TimeoutError("condition not met")


def case(fold, point):
    print(f"\nCASE folded={fold} cut={point}")
    home = Path(tempfile.mkdtemp(prefix="cut-"))
    os.environ["CODEX_HOME"] = str(home)
    path = home / "sessions/03/file-00039.bin"
    path.parent.mkdir(parents=True)
    (home / "archived_sessions").mkdir()
    path.write_bytes(old)
    os.utime(path, (time.time() - 8000,) * 2)
    mount = home / "fold-fs"
    store = home / "fold-store"
    health = mount / ".codexfold-health"
    cut = threading.Event()
    seen = []
    processes = []

    def log(child):
        for line in child.stderr:
            print(line.strip()[:500])
            if line.startswith("TRUNCATE " + point + " 81486 "):
                cut.set()

    def start(probe, auto):
        args = [binary, "fs", "serve", "--apply", "--canonical-namespace",
                "--mount", mount, "--native-root", home / "fold-native"]
        if auto:
            args.extend(["--enrollment-interval=2s", "--enrollment-stable-for=1s"])
        child = subprocess.Popen(args, stderr=subprocess.PIPE, text=True, errors="replace",
                                 env=dict(os.environ, FOLD_TRUNCATE_DIAGNOSTIC=probe))
        processes.append(child)
        threading.Thread(target=log, args=(child,), daemon=True).start()

        def ready():
            if child.poll() is not None:
                raise RuntimeError(f"service exited: {child.returncode}")
            current = health.read_bytes()
            if not current.startswith(b"codexfold-") or current in seen:
                return False
            seen.append(current)
            return True

        wait_until(ready)
        return child

    try:
        service = start(point, fold)
        subprocess.run([binary, "fs", "namespace", "activate", "--apply"],
                       check=True, stdout=subprocess.DEVNULL, timeout=60)
        if fold:
            wait_until(lambda: len(list(store.glob("fs/sessions/*/state.json"))) == 1
                       and not list(store.glob("fs/snapshots/*/native.jsonl"))
                       and not list(store.glob("objects/*/*")))
        print("states", len(list(store.glob("fs/sessions/*/state.json"))))
        assert path.read_bytes() == old
        done = threading.Event()
        status = []

        def truncate():
            try:
                print("begin os.truncate", time.time_ns())
                os.truncate(path, len(new))
                status.append("success")
            except OSError as e:
                status.append(f"error {e!r}")
            finally:
                print("end os.truncate", time.time_ns(), status)
                done.set()

        t = threading.Thread(target=truncate)
        t.start()
        if point in ("before", "after"):
            assert cut.wait(16), "did not reach the expected callback"
        else:
            assert done.wait(16), "truncate response timed out"
        if point != "control":
            print("killing only the observed process", time.time_ns(), service.pid)
            service.kill()
            service.wait(timeout=20)
            assert done.wait(20)
            start("inspect", False)
        t.join(20)
        actual = path.read_bytes()
        print("OBSERVED", fold, point, status, describe(actual), "old?", actual == old, "new?", actual == new)
        if not status or actual not in (old, new) or (status == ["success"] and actual != new) or (point == "control" and status != ["success"]):
            print("SECOND READ", describe(path.read_bytes()))
            raise AssertionError("unexpected truncate result")
        print("PASS", fold, point)
    finally:
        for child in processes:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=20)


for folded in (False, True):
    for point in ("control", "before", "after", "returned"):
        case(folded, point)
