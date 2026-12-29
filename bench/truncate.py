"""One generated file, one operation. Only runs on a disposable hosted runner."""
import ctypes
import hashlib
import msvcrt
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

print("PYTHON", sys.version)
kernel = ctypes.WinDLL("kernel32", use_last_error=True)
end = kernel.SetEndOfFile
end.argtypes = (ctypes.c_void_p,)
end.restype = ctypes.c_int
info = kernel.SetFileInformationByHandle
info.argtypes = (ctypes.c_void_p, ctypes.c_int, ctypes.c_void_p, ctypes.c_uint32)
info.restype = ctypes.c_int
chsize = ctypes.CDLL("ucrtbase", use_errno=True)._chsize_s
chsize.argtypes = (ctypes.c_int, ctypes.c_longlong)
chsize.restype = ctypes.c_int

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


def limit(api, path, size):
    if api == "os.truncate":
        os.truncate(path, size)
        return True, "returned None"
    fd = os.open(path, os.O_WRONLY | os.O_BINARY | os.O_NOINHERIT)
    try:
        handle = msvcrt.get_osfhandle(fd)
        if api == "os.ftruncate":
            os.ftruncate(fd, size)
            return True, "returned None"
        if api == "_chsize_s":
            ctypes.set_errno(0)
            result = chsize(fd, size)
            err = ctypes.get_errno()
            return result == 0, f"return={result} errno={err}"
        if api == "SetEndOfFile":
            assert os.lseek(fd, size, os.SEEK_SET) == size
            ctypes.set_last_error(0)
            result = end(handle)
        elif api == "SetFileInformationByHandle":
            value = ctypes.c_longlong(size)
            ctypes.set_last_error(0)
            result = info(handle, 6, ctypes.byref(value), ctypes.sizeof(value))
        else:
            raise RuntimeError(api)
        err = ctypes.get_last_error()
        return bool(result), f"return={result} winerror={err if not result else '-'}"
    finally:
        try:
            os.close(fd)
        except OSError as e:
            print("CLOSE", repr(e))


def case(api, fold, point):
    print(f"\nCASE {api} folded={fold} cut={point}")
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
    markers = []
    seen = []
    processes = []

    def log(child):
        for line in child.stderr:
            print(line.strip()[:500])
            if line.startswith("TRUNCATE ") and line.split()[2] == "81486":
                markers.append(line.split()[1])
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
        service = start(point, False)
        subprocess.run([binary, "fs", "namespace", "activate", "--apply"],
                       check=True, stdout=subprocess.DEVNULL, timeout=60)
        if fold:
            service.terminate()
            service.wait(timeout=20)
            service = start(point, True)
            wait_until(lambda: len(list(store.glob("fs/sessions/*/state.json"))) == 1
                       and not list(store.glob("fs/snapshots/*/native.jsonl"))
                       and not list(store.glob("objects/*/*")))
        states = len(list(store.glob("fs/sessions/*/state.json")))
        print("states", states)
        assert states == int(fold)
        assert path.read_bytes() == old
        done = threading.Event()
        status = []

        def truncate():
            try:
                print("begin", api, time.time_ns())
                status.append(limit(api, path, len(new)))
            except OSError as e:
                status.append((False, repr(e)))
            finally:
                print("end", api, time.time_ns(), status)
                done.set()

        t = threading.Thread(target=truncate)
        t.start()
        if point in ("before", "after"):
            assert cut.wait(16), "did not reach the expected callback"
            assert not done.is_set(), "operation had returned before the kill"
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
        second = path.read_bytes()
        print("OBSERVED", api, fold, point, status, describe(actual), "old?", actual == old, "new?", actual == new,
              "same again?", actual == second, "trace", markers)
        assert second == actual and actual in (old, new), "unexpected bytes"
        assert len(status) == 1, "caller did not return"
        success, detail = status[0]
        if success and actual != new:
            raise AssertionError(f"{api} reported success but both reads got all the old bytes")
        if point in ("control", "returned"):
            assert success and actual == new, "uninterrupted truncate failed"
        if point == "before":
            assert actual == old and markers == ["before"], "wrong boundary at entry"
        if point == "after":
            assert actual == new and markers == ["before", "after"], "wrong boundary at exit"
        print("PASS", api, fold, point)
    finally:
        for child in processes:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=20)


for api in sys.argv[2:]:
    for folded in (False, True):
        for point in ("control", "before", "after", "returned"):
            case(api, folded, point)
