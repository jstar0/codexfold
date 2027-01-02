"""Write everything back when the installed service hangs: stopped with SIGSTOP, or suspended on Windows.

Only on a disposable GitHub runner."""
import os, random, subprocess, sys, tempfile, threading
from pathlib import Path
from time import monotonic, sleep, time

WINDOWS = os.name == "nt"
assert os.environ.get("GITHUB_ACTIONS") == "true"
CASE = os.environ["CASE"]
binary = Path(sys.argv[1]).resolve(strict=True)
home = Path(tempfile.mkdtemp(prefix="fold-unmountable-")).resolve()
os.environ["CODEX_HOME"] = str(home)
store = home / "fold-store"
COUNT = int(os.environ.get("COUNT", "300"))


def call(*args, timeout=900, check=True):
    began = monotonic()
    done = subprocess.Popen([str(a) for a in args], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace")
    try:
        out = done.communicate(timeout=timeout)[0].strip()
    except subprocess.TimeoutExpired:
        # It may hang in the system, where nothing can end it.
        print(f"BENCH {CASE}: {' '.join(str(a) for a in args[1:])} did not end in {timeout}s, {states()} files are still folded", flush=True)
        os._exit(1)
    print(f"$ {' '.join(str(a) for a in args[1:])} -> {done.returncode} in {monotonic()-began:.1f}s\n{out[-3000:]}", flush=True)
    if check and done.returncode:
        raise RuntimeError("command failed")
    return done.returncode, out


def fold(*args, **more):
    return call(binary, *args, **more)


def wait_for(what, condition, timeout=300):
    end = monotonic() + timeout
    while not condition():
        if monotonic() > end:
            raise TimeoutError(what)
        sleep(0.1)


def states():
    return len(list(store.glob("fs/sessions/*/state.json")))


def healthy():
    try:
        return (home / "fold-fs" / ".codexfold-health").read_bytes().startswith(b"codexfold-")
    except OSError:
        return False


def partial(path):
    """What a killed write-back left next to the file it was writing."""
    if False:
        print("left behind:", path.name, path.stat().st_size)
        return True
    return False


def compare(where=home):
    for path, expected in files.items():
        actual = (where / path).read_bytes()
        assert actual == expected, (path, len(actual), len(expected))
    for directory in {p.parent for p in files}:
        assert {p.name for p in files if p.parent == directory} == {n for n in os.listdir(where / directory) if not partial(where / directory / n)}, directory


def service_pid():
    if not WINDOWS:
        return int(subprocess.check_output(["systemctl", "--user", "show", "-P", "MainPID", "com.codexfold.fs.service"], text=True))
    out = subprocess.run([str(binary), "fs", "service", "status", "--json"], capture_output=True, text=True).stdout
    import re
    found = re.search(r'"daemon_pid":\s*(\d+)', out)
    return int(found[1]) if found else 0


def suspend(pid):
    if WINDOWS:
        import ctypes
        from ctypes import wintypes
        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        kernel.OpenProcess.restype = wintypes.HANDLE
        handle = kernel.OpenProcess(0x0800, False, pid)
        assert handle, ctypes.get_last_error()
        status = ctypes.WinDLL("ntdll").NtSuspendProcess(wintypes.HANDLE(handle))
        assert status == 0, status
    else:
        os.kill(pid, 19)
    print("suspended", pid, flush=True)


def other_program(code, *args):
    """A program like Codex. It may wait for the mount, so it is never this one."""
    return subprocess.Popen([sys.executable, "-u", "-c", code, *map(str, args)], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)


def break_mount():
    """After this, no mount is possible. The service that runs is killed, as in a crash."""
    pid = service_pid()
    print("service", pid, flush=True)
    if WINDOWS:
        if pid and CASE != "stopped":
            call("taskkill", "/F", "/PID", pid, check=False)
        call("msiexec", "/x", os.environ["WINFSP_MSI"], "/qn", "/norestart", check=False)
        for name in Path(r"C:\Program Files (x86)\WinFsp\bin").glob("winfsp-*.dll"):
            try:
                name.rename(name.with_suffix(".gone"))
            except OSError as error:
                print(name, error)
    else:
        call("sudo", "chmod", "000", "/dev/fuse")
        if pid and CASE != "stopped":
            call("kill", "-9", pid, check=False)
    sleep(3)
    assert not healthy(), "it is still mounted"


def repair_mount():
    call("sudo", "chmod", "666", "/dev/fuse")


rng = random.Random(7)
pieces = [rng.randbytes(1400) for _ in range(300)]
files = {}
for i in range(COUNT):
    path = Path("archived_sessions" if i % 5 == 0 else "sessions") / f"{i % 12:02}" / f"file-{i:05}.bin"
    files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 400)))
    (home / path).parent.mkdir(parents=True, exist_ok=True)
    (home / path).write_bytes(files[path])
    old = time() - 7200
    os.utime(home / path, (old, old))
(home / "sessions").mkdir(exist_ok=True)
fold("fs", "service", "install", "--apply", "--canonical-namespace", "--enrollment-interval", "2s", "--enrollment-stable-for", "1s")
wait_for("mount", healthy)
fold("fs", "namespace", "activate", "--apply")
wait_for("folded", lambda: states() >= COUNT, 900)
compare()
# Written after folding: bytes that are only in the store's delta.
for path in list(files)[::3]:
    extra = rng.randbytes(700)
    with (home / path).open("ab") as stream:
        stream.write(extra)
    files[path] += extra
for path in list(files)[1::7]:
    with (home / path).open("r+b") as stream:
        stream.seek(100)
        stream.write(b"CHANGED")
    files[path] = files[path][:100] + b"CHANGED" + files[path][107:]
gone = list(files)[5::50]
for path in gone:
    (home / path).unlink()
    del files[path]
compare()
print("folded", states(), "files", len(files), flush=True)

names = list(files)
pid = service_pid()
assert pid
writer = reader = None
if CASE == "open":
    writer = other_program("""
import sys
f = open(sys.argv[1], "ab", buffering=0)
f.write(b"before the hang"); print("written")
sys.stdin.readline()
try:
    f.write(b"lost"); print("write went through")
except OSError as error: print("write failed:", error)
""", home / names[0])
    assert writer.stdout.readline().strip() == "written"
    files[names[0]] += b"before the hang"
if CASE == "middle":
    # The command is at work with a healthy mount when the service stops.
    threading.Timer(float(os.environ.get("AFTER", "3")), suspend, [pid]).start()
else:
    suspend(pid)
    if CASE == "unmounted":
        call("fusermount3", "-uz", home / "fold-fs")
    else:
        reader = other_program("import sys\ntry: print(len(open(sys.argv[1],'rb').read()))\nexcept OSError as error: print('read failed:', error)", home / names[1])
        sleep(2)
        assert reader.poll() is None, "the mount still answers"
    if CASE == "asked":
        # Nothing else may hang either.
        code, out = fold("fs", "restore-all", "--json", timeout=60, check=False)
        code, out = fold("fs", "service", "status", timeout=60, check=False)
began = monotonic()
code, out = fold("fs", "restore-all", "--apply", timeout=int(os.environ.get("LIMIT", "600")))
print(f"BENCH {CASE} restore-all took {monotonic()-began:.0f}s", flush=True)
assert "failed=0" in out and "ready_to_deactivate=true" in out
for program in (reader, writer):
    if program:
        out, _ = program.communicate("go\n", timeout=60)
        print("the other program:", out.strip(), flush=True)
fold("fs", "service", "stop", "--apply")
fold("fs", "namespace", "deactivate", "--apply")
for name in ("sessions", "archived_sessions"):
    assert (home / name).is_dir() and not (home / name).is_symlink() and os.path.realpath(home / name) == str(home / name)
compare()
for path in gone:
    assert not (home / path).exists()
print("BENCH", CASE, "all", len(files), "files are ordinary and the same, byte for byte")
