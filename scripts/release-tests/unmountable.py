"""Proof for issue 120: write everything back when nothing can be mounted, with the installed service.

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
    done = subprocess.run([str(a) for a in args], capture_output=True, text=True, errors="replace", timeout=timeout)
    out = (done.stdout + done.stderr).strip()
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
    if CASE == "killed" and path.name.startswith(".materialize-"):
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

if CASE == "working":
    # Nothing changes while the mount works: an open file is not written back underneath.
    path = list(files)[0]
    with (home / path).open("ab", buffering=0) as stream:
        code, out = fold("fs", "restore-all", "--apply", check=False)
        assert code, "an open file was written back"
        stream.write(b"still open")
        files[path] += b"still open"
        compare()
        assert states() >= 1
else:
    if CASE == "stopped":
        fold("fs", "service", "stop", "--apply")
    break_mount()

if CASE == "killed":
    # The command is killed again and again, its children stay or go as they like.
    for n in range(25):
        process = subprocess.Popen([str(binary), "fs", "restore-all", "--apply"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True)
        sleep(rng.uniform(0.2, 6))
        ended = process.poll()
        if n % 2 == 0:
            process.kill()  # its children go on
        elif WINDOWS:
            subprocess.run(["taskkill", "/F", "/T", "/PID", str(process.pid)], capture_output=True)
        else:
            try:
                os.killpg(process.pid, 9)
            except ProcessLookupError:
                pass
        process.wait()
        print(f"kill {n}: ended before={ended} folded left={states()}", flush=True)
        if not states():
            break
if CASE == "full":
    import shutil
    filler = home / "filler"
    free = shutil.disk_usage(home).free
    code, out = fold("fs", "restore-all", check=False)
    reserve = int(os.environ.get("RESERVE", str(5 << 30)))
    size = max(0, free - reserve - (30 << 20))
    print("free", free, "filler", size, flush=True)
    if WINDOWS:
        call("fsutil", "file", "createnew", filler, size)
    else:
        call("fallocate", "-l", size, filler)
    code, out = fold("fs", "restore-all", "--apply", check=False)
    assert code and states(), "the disk was not full"
    filler.unlink()
back = None
if CASE == "returns":
    back = threading.Timer(4, repair_mount)
    back.start()
code, out = fold("fs", "restore-all", "--apply")
assert "failed=0" in out and "ready_to_deactivate=true" in out
if back:
    back.join()
    sleep(8)
    print("the mount is healthy again:", healthy())
fold("fs", "service", "stop", "--apply")
fold("fs", "namespace", "deactivate", "--apply")
for name in ("sessions", "archived_sessions"):
    assert (home / name).is_dir() and not (home / name).is_symlink() and os.path.realpath(home / name) == str(home / name)
compare()
for path in gone:
    assert not (home / path).exists()
print("BENCH", CASE, "all", len(files), "files are ordinary and the same, byte for byte")
