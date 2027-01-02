#!/usr/bin/env python3
"""Lets an installed CodexFold hang in several ways and waits for it to repair itself.

Only for GitHub's machines: it installs the service for the user it runs as.
Arguments: the program, then the cases to run; without any, all but the slow or busy disk and large writes.
--limit=180 takes the time of everyday use instead of a short one, and
--no-repairs is for a version that cannot repair itself, to compare."""
import json
import os
from pathlib import Path
import random
import shutil
import signal
import subprocess
import sys
import tempfile
from time import monotonic, sleep, time

if os.environ.get("GITHUB_ACTIONS") != "true":
    sys.exit("this test changes the computer it runs on; it is meant for GitHub's machines")

WINDOWS = os.name == "nt"
PROGRAM = Path(sys.argv[1]).resolve(strict=True)
REPAIRS = "--no-repairs" not in sys.argv
CHOSEN = [a for a in sys.argv[2:] if not a.startswith("--")]
# Seconds that the service may hang, and seconds with an open file.
LIMIT = next((int(a[8:]) for a in sys.argv if a.startswith("--limit=")), 18)
OPEN_LIMIT = LIMIT * 10 / 3
WORK = Path.home() / "codexfold-repair-test"
HOME, EXPECTED = WORK / "codex", WORK / "expected"
STORE, MOUNT = HOME / "fold-store", HOME / "fold-fs"
UNIT = "com.codexfold.fs.service"
INSTALLED = Path.home() / (".codexfold/com.codexfold.fs.json" if WINDOWS else f".config/systemd/user/{UNIT}")
DAY = "sessions/2026/01/02"
os.environ["CODEX_HOME"] = str(HOME)


def finish(args, timeout):
    """Runs a command and leaves it behind if it is stuck in the mount, where it may not be able to end."""
    with tempfile.TemporaryFile() as output:
        process = subprocess.Popen([str(a) for a in args], stdout=output, stderr=subprocess.STDOUT)
        try:
            process.wait(timeout)
        except subprocess.TimeoutExpired:
            process.kill()
            return None, b""
        output.seek(0)
        return process.returncode, output.read()


def run(*args, check=True, timeout=120):
    status, output = finish(args, timeout)
    if check and status != 0:
        raise RuntimeError(f"{args}: {status} {output.decode(errors='replace')}")
    return output.decode(errors="replace").strip()


def service():
    """The process of the service, 0 while there is none."""
    if not WINDOWS:
        return int(run("systemctl", "--user", "show", "-P", "MainPID", UNIT))
    try:
        pid = int((STORE / "fs/service.lock").read_bytes() or 0)
    except (OSError, ValueError):
        return 0
    return pid if process_runs(pid) else 0


def leads_elsewhere(path):
    """Whether this is a link, without following it."""
    if not os.path.lexists(path):
        return False
    return os.path.islink(path) or bool(getattr(os.lstat(path), "st_file_attributes", 0) & 0x400)


def mounted():
    if WINDOWS:
        return leads_elsewhere(MOUNT)  # otherwise an ordinary folder is there
    return any(line.split()[4] == str(MOUNT) for line in Path("/proc/self/mountinfo").read_text().splitlines())


if WINDOWS:
    import ctypes
    from ctypes import wintypes

    kernel, ntdll = ctypes.WinDLL("kernel32", use_last_error=True), ctypes.WinDLL("ntdll")
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel.TerminateProcess.argtypes = [wintypes.HANDLE, wintypes.UINT]
    kernel.DuplicateHandle.argtypes = [wintypes.HANDLE, wintypes.HANDLE, wintypes.HANDLE, ctypes.POINTER(wintypes.HANDLE),
                                       wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.GetFileType.argtypes = [wintypes.HANDLE]
    kernel.CreateNamedPipeW.restype = wintypes.HANDLE
    kernel.GetExitCodeProcess.argtypes = [wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD)]
    ntdll.NtSuspendProcess.argtypes = ntdll.NtResumeProcess.argtypes = [wintypes.HANDLE]


def with_process(pid, access, do):
    handle = kernel.OpenProcess(access, False, pid)
    if not handle:
        return None
    try:
        return do(handle)
    finally:
        kernel.CloseHandle(handle)


def process_runs(pid):
    code = wintypes.DWORD()
    return bool(with_process(pid, 0x1000, lambda handle: kernel.GetExitCodeProcess(handle, code) and code.value == 259))


def silent_pipe(name):
    """Whoever reads from it waits. It lasts as long as this program. Following a link to it takes more than one."""
    for _ in range(16):
        if kernel.CreateNamedPipeW(name, 2, 0, 255, 256, 256, 0, None) in (None, wintypes.HANDLE(-1).value):
            raise ctypes.WinError(ctypes.get_last_error())


def stop_process(pid):
    if not WINDOWS:
        os.kill(pid, signal.SIGSTOP)
    elif with_process(pid, 0x0800, ntdll.NtSuspendProcess) != 0:
        raise ProcessLookupError(pid)


def continue_process(pid):
    if not WINDOWS:
        os.kill(pid, signal.SIGCONT)
    else:
        with_process(pid, 0x0800, ntdll.NtResumeProcess)


def kill_process(pid):
    if not WINDOWS:
        os.kill(pid, signal.SIGKILL)
    else:
        with_process(pid, 1, lambda handle: kernel.TerminateProcess(handle, 1))


def watched(pid):
    """Whether something would notice that the service hangs."""
    if WINDOWS or not REPAIRS:
        return True
    return bool(watches(pid))


def watches(pid):
    """The process that watches over the service, on Linux. It starts others as well."""
    try:
        children = [int(child) for task in Path(f"/proc/{pid}/task").iterdir()
                    for child in (task / "children").read_text().split()]
        return [child for child in children if b"watch-service" in Path(f"/proc/{child}/cmdline").read_bytes()]
    except OSError:
        return []


def restart(between=lambda: None):
    """Without waiting until it has started."""
    if WINDOWS:
        begin = monotonic()
        run(PROGRAM, "fs", "service", "stop", "--apply")
        if monotonic() - begin > 15:
            raise AssertionError("the service did not notice that it was asked to end")
        between()
        subprocess.Popen([str(PROGRAM), "fs", "service", "start", "--apply"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    else:
        run("systemctl", "--user", "stop", UNIT)
        between()
        run("systemctl", "--user", "start", "--no-block", UNIT)


def same():
    status, output = finish(["diff", "-rq", EXPECTED / "sessions", f"{HOME}/sessions/"], 4)
    if b" differ\n" in output:
        raise AssertionError(f"files are different: {output[:600].decode(errors='replace')}")
    return status == 0


def wait_until_same(limit):
    begin = monotonic()
    while monotonic() - begin < limit:
        if same():
            return monotonic() - begin
        sleep(0.2)
    return None


def write(name, seed, lines=3000):
    random.seed(seed)
    text = "".join(f'{{"ordinal":{i},"text":"made-up line {random.getrandbits(64):x}"}}\n' for i in range(lines)).encode()
    (EXPECTED / DAY / name).write_bytes(text)
    return text


def folded():
    return len(list((STORE / "fs/sessions").glob("*/state.json")))


def until(what, condition, limit=90):
    end = monotonic() + limit
    while not condition():
        if monotonic() > end:
            raise AssertionError(f"timed out: {what}")
        sleep(0.05)


def suspend():
    stop_process(service())


def at_work():
    suspend()


def while_it_starts():
    for _ in range(20):
        restart()
        end = monotonic() + 20
        while monotonic() < end:
            pid = service()
            if pid and watched(pid):
                stop_process(pid)
                if not mounted():
                    return
                continue_process(pid)
                break
    raise AssertionError("the service was always faster")


def while_it_folds():
    before = folded()
    for index in range(40):
        text = write(f"rollout-late-{index}.jsonl", f"late {index}")
        (HOME / DAY / f"rollout-late-{index}.jsonl").write_bytes(text)
    until("folding", lambda: folded() > before)
    suspend()


def taken_away():
    if WINDOWS:
        with_process(service(), 0x40, stop_volume)
    else:
        run("fusermount3", "-uz", MOUNT)


def stop_volume(process):
    """What WinFsp does when its driver goes. It has no command for it, so this looks for the handle of the volume."""
    winfsp = ctypes.WinDLL(r"C:\Program Files (x86)\WinFsp\bin\winfsp-x64.dll")
    for value in range(4, 20000, 4):
        copy = wintypes.HANDLE()
        if not kernel.DuplicateHandle(process, value, wintypes.HANDLE(-1), ctypes.byref(copy), 0, False, 2):
            continue
        try:
            if kernel.GetFileType(copy) in (1, 2) and winfsp.FspFsctlStop0(copy) == 0:
                return
        finally:
            kernel.CloseHandle(copy)
    raise AssertionError("the service has no volume")


def killed():
    kill_process(service())


def supervisor_killed():
    """The task scheduler starts it again within a minute."""
    run("taskkill", "/F", "/IM", "codexfold-service.exe")


def services_during(name, seconds):
    """Each one reads the whole store before it can mount."""
    seen, end = set(), monotonic() + seconds
    while monotonic() < end:
        seen.add(service())
        sleep(0.1)
    if mounted():
        raise AssertionError("there is a mount")
    print(f"{name}: {len(seen - {0})} services in {seconds} s without a mount", flush=True)
    return seen - {0}


def put_something_in_the_way():
    MOUNT.mkdir(exist_ok=True)
    MOUNT.chmod(0o700)
    (MOUNT / "in the way").write_text("made up")


def take_it_away():
    MOUNT.chmod(0o700)
    (MOUNT / "in the way").unlink()


def something_in_the_way():
    """A file is where the mount belongs, until somebody takes it away."""
    restart(put_something_in_the_way)
    until("a service", service)
    seen = services_during("something_in_the_way", 12)
    take_it_away()
    if REPAIRS and len(seen) != 1:
        raise AssertionError("the service did not stay")


def mounting_is_forbidden():
    """Nobody but the administrator may mount for a while."""
    run("sudo", "chmod", "600", "/dev/fuse")
    try:
        taken_away()
        seen = services_during("mounting_is_forbidden", 60)
    finally:
        run("sudo", "chmod", "666", "/dev/fuse")
    if REPAIRS and len(seen) != 2:  # the second one begins after 25 seconds
        raise AssertionError("the service did not stay")


def taken_away_and_suspended():
    # The mount goes first, so the service may just be about to end.
    pid = service()
    run("fusermount3", "-uz", MOUNT)
    try:
        stop_process(pid)
    except ProcessLookupError:
        pass


def ended_by_itself(name):
    """Waits for the end of a service that nobody stopped. It waits for something, and the rest of it goes on."""
    until("a service with a watch", lambda: service() and watched(service()))
    begin, pid = monotonic(), service()
    until(f"{name}: the service still waits", lambda: service() != pid, 4 * LIMIT)
    print(f"{name}: ended after {monotonic() - begin:.0f} s", flush=True)


def waits_in_its_start():
    """It reads the names of the files from a pipe that nobody writes to."""
    names = STORE / "fs/namespace.json"
    aside = names.with_suffix(".aside")

    def put():
        names.rename(aside)
        if WINDOWS:
            silent_pipe(r"\\.\pipe\codexfold-repair-test")
            names.symlink_to(r"\\.\pipe\codexfold-repair-test")
        else:
            os.mkfifo(names)
    restart(put)
    try:
        ended_by_itself("waits_in_its_start")
    finally:
        names.unlink()
        aside.rename(names)


def mounting_never_ends():
    """The service finds a program for mounting that does nothing, and does not end either."""
    programs = WORK / "programs"
    programs.mkdir()
    (programs / "fusermount3").write_text("#!/bin/sh\nexec sleep 100000\n")
    (programs / "fusermount3").chmod(0o755)
    extra = INSTALLED.with_name(UNIT + ".d") / "path.conf"
    extra.parent.mkdir(exist_ok=True)
    extra.write_text(f'[Service]\nEnvironment="PATH={programs}:/usr/bin:/bin"\n')
    run("systemctl", "--user", "stop", UNIT)
    run("systemctl", "--user", "daemon-reload")
    run("systemctl", "--user", "start", "--no-block", UNIT)
    try:
        ended_by_itself("mounting_never_ends")
    finally:
        extra.unlink()
        run("systemctl", "--user", "daemon-reload")
        (programs / "fusermount3").unlink()


def repaired(name, limit):
    waited = wait_until_same(limit)
    print(f"{name}: {'stays broken' if waited is None else f'back after {waited:.1f} s'}", flush=True)
    return waited is not None


def mend():
    """What a person who knows the cause would do, for a version without repairs."""
    killed()
    print("  by hand:", wait_until_same(90), flush=True)


def again_and_again():
    """Each time that did not help makes the next break longer. The later ones hang
    as soon as they start, while the mount of the last one is still there."""
    times = []
    for _ in range(3):
        until("a service", lambda: service() and watched(service()) and mounted())
        suspend()
        begin, pid = monotonic(), service()
        until("the next service", lambda: service() not in (0, pid), 8 * LIMIT)
        times.append(monotonic() - begin)
    print("again_and_again: ended after", *(f"{t:.0f} s" for t in times), flush=True)
    if times[2] < 1.7 * LIMIT:
        raise AssertionError("the break did not become longer")
    if wait_until_same(60) is None:
        raise AssertionError("it did not come back")


WRITER = """
import os, random, sys, time
path, confirmed = sys.argv[1:3]
file = os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CREAT | getattr(os, "O_BINARY", 0))
with open(confirmed, "w", buffering=1) as log:
    for number in range(10**9):
        random.seed(number)
        line = (f"{number} " + "x" * random.randrange(int(sys.argv[3]))).encode() + b"\\n"
        try:
            written = os.write(file, line)
        except OSError as error:
            print(number, 0, error, file=log)
            break
        print(number, written, len(line), file=log)
        if written != len(line):
            break
        time.sleep(0.002)
"""


def written_by(confirmed, size):
    """What the program was told that it has written, and the line after that."""
    content = bytearray()
    for entry in confirmed.read_text().splitlines():
        number, written = (int(value) for value in entry.split()[:2])
        random.seed(number)
        line = (f"{number} " + "x" * random.randrange(size)).encode() + b"\n"
        content += line[:written]
        if written != len(line):
            return bytes(content), line[written:]
    raise AssertionError("the program got no error")


def open_file(size=100000):
    """With an open file it takes longer, and every write is there or reported."""
    name, confirmed = f"{DAY}/rollout-open-{size}.jsonl", WORK / "confirmed"
    writer = subprocess.Popen([sys.executable, "-c", WRITER, HOME / name, confirmed, str(size)])
    sleep(2)
    pid = service()
    begin = monotonic()
    suspend()
    until("the next service", lambda: service() not in (0, pid), 3 * OPEN_LIMIT)
    waited = monotonic() - begin
    writer.wait(30)
    content, waiting = written_by(confirmed, size)
    print(f"open_file: ended after {waited:.0f} s, {len(content):,} bytes were confirmed;",
          confirmed.read_text().splitlines()[-1], flush=True)
    if waited < OPEN_LIMIT * 0.9:
        raise AssertionError("it did not wait for the program")
    if f"(process {writer.pid}) had a file open" not in log_text():
        raise AssertionError("the log does not say who had a file open")
    until("the file", lambda: finish(["stat", HOME / name], LIMIT)[0] == 0)
    found = (HOME / name).read_bytes()
    # The kernel passes on at most 128 KiB at once. What the program was told about is in content already,
    # so only a longer write can be there in part without the program knowing.
    # WinFsp passes on a write of any length at once.
    partly = not WINDOWS and size > 2**17 and len(content) < len(found) and (content + waiting).startswith(found)
    if found not in (content, content + waiting) and not partly:
        raise AssertionError(f"{len(found)} bytes, and the program was told {len(content)}, then {len(waiting)}")
    print(f"open_file: of the write that waited, {len(found) - len(content):,} of {len(waiting):,} bytes are there", flush=True)
    (EXPECTED / name).write_bytes(found)
    if not repaired("open_file", 60):
        raise AssertionError("it did not come back")


def large_writes():
    open_file(900000)


def log_text():
    return "".join(log.read_text(errors="replace") for log in sorted((STORE / "service/logs").glob("*")))


def without_end(name, seconds):
    """Somebody reads everything again and again, and the service must not be ended."""
    pid, slowest, rounds, end = service(), 0.0, 0, monotonic() + seconds
    while monotonic() < end:
        begin = monotonic()
        finish([sys.executable, "-c", "import os, sys; os.path.exists(sys.argv[1])", MOUNT / f"absent-{begin}"], 10 * LIMIT)
        slowest, rounds = max(slowest, monotonic() - begin), rounds + 1
        finish(["diff", "-rq", EXPECTED / "sessions", f"{HOME}/sessions/"], LIMIT)
        if service() != pid:
            raise AssertionError("the service was ended")
    print(f"{name}: not ended in {seconds:.0f} s, {rounds} rounds, slowest answer {slowest:.1f} s", flush=True)


WRITE_FILES = """
import sys, time
for number in range(10**9):
    with open(f"{sys.argv[1]}/rollout-new-{number % 50}.jsonl", "w") as file:
        file.writelines(f"{number + line}\\n" for line in range(60000))
    time.sleep(0.5)
"""


def write_new_files():
    """Folding has something to do meanwhile."""
    return subprocess.Popen([sys.executable, "-c", WRITE_FILES, HOME / DAY / ".."])


def full_processor():
    busy = [subprocess.Popen([sys.executable, "-c", "while True: pass"]) for _ in range(16 * os.cpu_count())]
    files = write_new_files()
    try:
        without_end("full_processor", OPEN_LIMIT)
    finally:
        for process in [files, *busy]:
            process.kill()
    for path in (HOME / DAY / "..").glob("rollout-new-*"):
        path.unlink()
    if not repaired("full_processor, afterwards", 60):
        raise AssertionError("it does not work afterwards")


DISK_WORK = """
import os, random, sys
with open(sys.argv[1], "wb") as file:
    while True:
        file.seek(random.randrange(256) << 20)
        file.write(os.urandom(1 << 20))
        file.flush()
        os.fsync(file.fileno())
"""


def busy_disk():
    """Programs write as much as the disk takes, and wait for it each time."""
    busy = [subprocess.Popen([sys.executable, "-c", DISK_WORK, WORK / f"busy-{n}"]) for n in range(16)]
    files = write_new_files()
    try:
        without_end("busy_disk", OPEN_LIMIT)
    finally:
        for process in [files, *busy]:
            process.kill()
            process.wait()
    for path in [*(HOME / DAY / "..").glob("rollout-new-*"), *WORK.glob("busy-*")]:
        path.unlink()
    if not repaired("busy_disk, afterwards", 60):
        raise AssertionError("it does not work afterwards")


def disk_is(kind):
    """Changes what the disk does while it is in use."""
    table = run("sudo", "dmsetup", "table", "codexfold-slow").split()
    size, device = table[1], table[3]
    wanted = f"0 {size} delay {device} 0 100" if kind == "slow" else f"0 {size} linear {device} 0"
    run("sudo", "dmsetup", "suspend", "--nolockfs", "codexfold-slow")
    run("sudo", "dmsetup", "load", "codexfold-slow", "--table", wanted)
    run("sudo", "dmsetup", "resume", "codexfold-slow")


def slow_disk():
    """Each access takes 0.1 s, and again and again the disk stands still."""
    files = write_new_files()
    disk_is("slow")
    standstill = subprocess.Popen(["bash", "-c", f"while :; do sudo dmsetup suspend --noflush --nolockfs codexfold-slow; "
                                   f"sleep {LIMIT / 2}; sudo dmsetup resume codexfold-slow; sleep {LIMIT / 6}; done"])
    try:
        without_end("slow_disk", OPEN_LIMIT)
    finally:
        standstill.kill()
        files.kill()
        sleep(1)
        run("sudo", "dmsetup", "resume", "codexfold-slow")
        disk_is("fast")
    for path in (HOME / DAY / "..").glob("rollout-new-*"):
        path.unlink()
    if not repaired("slow_disk, afterwards", 120):
        raise AssertionError("it does not work afterwards")


def slow_start():
    """Each access takes 0.1 s, and nothing is in memory any more."""
    run("systemctl", "--user", "stop", UNIT)
    run("sync")
    run("sudo", "sysctl", "vm.drop_caches=3")
    disk_is("slow")
    try:
        begin = monotonic()
        run("systemctl", "--user", "start", "--no-block", UNIT)
        until("a service", service)
        pid = service()
        until("the mount", lambda: mounted() or service() != pid, 1200)
        if service() != pid:
            raise AssertionError("the service was ended")
        print(f"slow_start: not ended, a mount after {monotonic() - begin:.0f} s", flush=True)
    finally:
        disk_is("fast")
    if not repaired("slow_start, afterwards", 120):
        raise AssertionError("it does not work afterwards")


def mount_slow_disk():
    WORK.mkdir()
    image = Path.home() / "codexfold-slow.img"
    run("truncate", "-s", "12G", image)
    device = run("sudo", "losetup", "--find", "--show", image)
    run("sudo", "mkfs.ext4", "-q", device)
    sectors = run("sudo", "blockdev", "--getsz", device)
    run("sudo", "modprobe", "dm-delay")
    run("sudo", "dmsetup", "create", "codexfold-slow", "--table", f"0 {sectors} linear {device} 0")
    run("sudo", "mount", "/dev/mapper/codexfold-slow", WORK)
    run("sudo", "chown", f"{os.getuid()}:{os.getgid()}", WORK)


def package(install):
    if WINDOWS:
        run("msiexec", "/i" if install else "/x", os.environ["WINFSP_MSI"], "/qn", timeout=300)
    else:
        run("sudo", "apt-get", "install" if install else "remove", "-y", "fuse3", timeout=300)


def missing():
    return json.loads(run(PROGRAM, "setup", "status", "--json")).get("missing", "")


def package_missing():
    """Somebody removes what the mount needs, and installs it again after a while."""
    print("package_missing: before", repr(missing()), flush=True)
    restart(lambda: package(False))
    print("package_missing: removed", repr(missing()), flush=True)
    until("a service", service)
    seen = services_during("package_missing", 45)
    package(True)
    print("package_missing: installed", repr(missing()), flush=True)


def turn_off_without_a_mount():
    """The service never had one, and goes on trying while the files are written back."""
    for index in range(20):  # It still has to clear these away.
        for folder in (HOME, EXPECTED):
            (folder / DAY / f"rollout-{index}.jsonl").unlink()
    restart(put_something_in_the_way)
    until("a service", service)
    first = service()
    until("the service that tries for longer", lambda: service() not in (0, first))
    sleep(10)
    begin = monotonic()
    status, output = finish([PROGRAM, "fs", "restore-all", "--apply"], 400)
    print(f"restore-all without a mount: {status} after {monotonic() - begin:.0f} s", flush=True)
    if status != 0:
        print(output.decode(errors="replace")[-3000:], flush=True)
    run(PROGRAM, "fs", "service", "stop", "--apply")
    take_it_away()


def main():
    shutil.rmtree(WORK, ignore_errors=True)
    if CHOSEN in (["slow_disk"], ["slow_start"]):
        mount_slow_disk()
    (HOME / DAY).mkdir(parents=True)
    (EXPECTED / DAY).mkdir(parents=True)
    for index in range(300):
        name = f"rollout-{index}.jsonl"
        (HOME / DAY / name).write_bytes(write(name, index, 400))
        os.utime(HOME / DAY / name, (time() - 7200, time() - 7200))
    run(PROGRAM, "setup", "start", "--apply", "--install-argument=--enrollment-interval=2s",
        "--install-argument=--enrollment-stable-for=1s", "--install-argument=--enrollment-batch-size=8")
    if REPAIRS and WINDOWS:
        run(PROGRAM, "fs", "service", "stop", "--apply")
        definition = json.loads(INSTALLED.read_bytes())
        definition["arguments"] += ["--silence-limit", f"{LIMIT}s"]
        INSTALLED.write_text(json.dumps(definition))
        run(PROGRAM, "fs", "service", "start", "--apply")
    elif REPAIRS:
        command = next(line for line in INSTALLED.read_text().splitlines() if line.startswith("ExecStart="))
        extra = INSTALLED.with_name(UNIT + ".d") / "limit.conf"
        extra.parent.mkdir()
        extra.write_text(f'[Service]\nExecStart=\n{command} "--silence-limit" "{LIMIT}s"\n')
        run("systemctl", "--user", "daemon-reload")
        run("systemctl", "--user", "restart", UNIT)
    until("folding", lambda: folded() >= 200, 300)
    failed = not repaired("at first", 60)
    if REPAIRS and not WINDOWS:
        child = watches(service())[0]
        sleep(5)
        status = Path(f"/proc/{child}/status").read_text()
        print("the watch:", *[line.split(None, 1)[1] for line in status.splitlines() if line.startswith(("VmRSS", "RssAnon", "VmData"))], flush=True)
    cases = [killed, taken_away, at_work, while_it_starts, while_it_folds, waits_in_its_start]
    cases += [supervisor_killed] if WINDOWS else [taken_away_and_suspended, mounting_never_ends, mounting_is_forbidden]
    cases += [something_in_the_way, package_missing]
    for case in cases if not failed else []:
        if CHOSEN and case.__name__ not in CHOSEN:
            continue
        case()
        if not repaired(case.__name__, 400 if REPAIRS or case is supervisor_killed else 60):
            failed = failed or REPAIRS
            mend()
        sleep(1.5 * LIMIT if REPAIRS else 2)  # It has to work for a while, or the next break is longer.
    for case in (again_and_again, open_file, large_writes, full_processor, busy_disk, slow_disk, slow_start) if REPAIRS and not failed else ():
        if case.__name__ not in CHOSEN and (CHOSEN or case in (large_writes, busy_disk, slow_disk, slow_start)):
            continue
        try:
            case()
        except AssertionError as error:
            print(f"{case.__name__}: {error}", flush=True)
            failed = True
            mend()
        if len(CHOSEN) != 1:
            sleep(1.5 * LIMIT)
    if service() and mounted():
        if REPAIRS and (not CHOSEN or "turn_off_without_a_mount" in CHOSEN):
            turn_off_without_a_mount()
        else:
            run(PROGRAM, "fs", "restore-all", "--apply", timeout=300)
            run(PROGRAM, "fs", "service", "stop", "--apply")
        run(PROGRAM, "fs", "namespace", "deactivate", "--apply", check=False)
        ordinary = not leads_elsewhere(HOME / "sessions") and not mounted() and same()
        print("turned off:", "every file is the same" if ordinary else "FAILED", flush=True)
        failed = failed or not ordinary
    print("--- service")
    print(log_text()[-12000:])
    if not WINDOWS:
        run("systemctl", "--user", "disable", "--now", UNIT, check=False)
    sys.exit(failed)


main()
