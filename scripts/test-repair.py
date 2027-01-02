#!/usr/bin/env python3
"""Lets an installed CodexFold hang in several ways and waits for it to repair itself.

Only for GitHub's machines: it installs the service for the user it runs as.
Arguments: the program, then the cases to run; without any, all but the slow disk and large writes.
--limit=180 takes the time of everyday use instead of a short one, and
--no-repairs is for a version that cannot repair itself, to compare."""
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
INSTALLED = Path.home() / ".config/systemd/user" / UNIT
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
    return int(run("systemctl", "--user", "show", "-P", "MainPID", UNIT))  # 0 while it is not running


def mounted():
    return any(line.split()[4] == str(MOUNT) for line in Path("/proc/self/mountinfo").read_text().splitlines())


def watches(pid):
    """The process that watches over the service, on Linux. It starts others as well."""
    try:
        children = [int(child) for task in Path(f"/proc/{pid}/task").iterdir()
                    for child in (task / "children").read_text().split()]
        return [child for child in children if b"watch-service" in Path(f"/proc/{child}/cmdline").read_bytes()]
    except OSError:
        return []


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
    os.kill(service(), signal.SIGSTOP)


def at_work():
    suspend()


def while_it_starts():
    for _ in range(20):
        run("systemctl", "--user", "stop", UNIT)
        run("systemctl", "--user", "start", "--no-block", UNIT)
        end = monotonic() + 20
        while monotonic() < end:
            pid = service()
            if pid and (watches(pid) or not REPAIRS):
                os.kill(pid, signal.SIGSTOP)
                if not mounted():
                    return
                os.kill(pid, signal.SIGCONT)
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
    run("fusermount3", "-uz", MOUNT)


def killed():
    os.kill(service(), signal.SIGKILL)


def taken_away_and_suspended():
    # The mount goes first, so the service may just be about to end.
    pid = service()
    run("fusermount3", "-uz", MOUNT)
    try:
        os.kill(pid, signal.SIGSTOP)
    except ProcessLookupError:
        pass


def ended_by_itself(name):
    """Waits for the end of a service that nobody stopped. It waits for something, and the rest of it goes on."""
    until("a service with a watch", lambda: service() and watches(service()))
    begin, pid = monotonic(), service()
    until(f"{name}: the service still waits", lambda: service() != pid, 4 * LIMIT)
    print(f"{name}: ended after {monotonic() - begin:.0f} s", flush=True)


def waits_in_its_start():
    """It reads the names of the files from a pipe that nobody writes to."""
    names = STORE / "fs/namespace.json"
    aside = names.with_suffix(".aside")
    run("systemctl", "--user", "stop", UNIT)
    names.rename(aside)
    os.mkfifo(names)
    run("systemctl", "--user", "start", "--no-block", UNIT)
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
        until("a service", lambda: service() and watches(service()) and mounted())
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
file = os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CREAT)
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
    if f"python3 (process {writer.pid}) had a file open" not in log_text():
        raise AssertionError("the log does not say who had a file open")
    until("the file", lambda: finish(["stat", HOME / name], LIMIT)[0] == 0)
    found = (HOME / name).read_bytes()
    # The kernel passes on at most 128 KiB at once. What the program was told about is in content already,
    # so only a longer write can be there in part without the program knowing.
    partly = size > 2**17 and len(content) < len(found) and (content + waiting).startswith(found)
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
        finish(["stat", MOUNT / f"absent-{begin}"], 10 * LIMIT)
        slowest, rounds = max(slowest, monotonic() - begin), rounds + 1
        finish(["diff", "-rq", EXPECTED / "sessions", f"{HOME}/sessions/"], LIMIT)
        if service() != pid:
            raise AssertionError("the service was ended")
    print(f"{name}: not ended in {seconds:.0f} s, {rounds} rounds, slowest answer {slowest:.1f} s", flush=True)


def write_new_files():
    """Folding has something to do meanwhile."""
    return subprocess.Popen(["bash", "-c", 'for i in $(seq 1 100000); do seq "$i" 60000 > "$0/rollout-new-$((i % 50)).jsonl"; sleep 0.5; done',
                             HOME / DAY / ".."])


def full_processor():
    busy = [subprocess.Popen(["sh", "-c", "while :; do :; done"]) for _ in range(16 * os.cpu_count())]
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
    if REPAIRS:
        command = next(line for line in INSTALLED.read_text().splitlines() if line.startswith("ExecStart="))
        extra = INSTALLED.with_name(UNIT + ".d") / "limit.conf"
        extra.parent.mkdir()
        extra.write_text(f'[Service]\nExecStart=\n{command} "--silence-limit" "{LIMIT}s"\n')
        run("systemctl", "--user", "daemon-reload")
        run("systemctl", "--user", "restart", UNIT)
    until("folding", lambda: folded() >= 200, 300)
    failed = not repaired("at first", 60)
    if REPAIRS:
        child = watches(service())[0]
        sleep(5)
        status = Path(f"/proc/{child}/status").read_text()
        print("the watch:", *[line.split(None, 1)[1] for line in status.splitlines() if line.startswith(("VmRSS", "RssAnon", "VmData"))], flush=True)
    cases = [killed, taken_away, at_work, while_it_starts, while_it_folds, taken_away_and_suspended, waits_in_its_start, mounting_never_ends]
    for case in cases if not failed else []:
        if CHOSEN and case.__name__ not in CHOSEN:
            continue
        case()
        if not repaired(case.__name__, 8 * LIMIT if REPAIRS else 60):
            failed = failed or REPAIRS
            mend()
        sleep(1.5 * LIMIT if REPAIRS else 2)  # It has to work for a while, or the next break is longer.
    for case in (again_and_again, open_file, large_writes, full_processor, slow_disk, slow_start) if REPAIRS and not failed else ():
        if case.__name__ not in CHOSEN and (CHOSEN or case in (large_writes, slow_disk, slow_start)):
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
        run(PROGRAM, "fs", "restore-all", "--apply", timeout=300)
        run(PROGRAM, "fs", "service", "stop", "--apply")
        run(PROGRAM, "fs", "namespace", "deactivate", "--apply")
        ordinary = not (HOME / "sessions").is_symlink() and not mounted() and same()
        print("turned off:", "every file is the same" if ordinary else "FAILED", flush=True)
        failed = failed or not ordinary
    print("--- service")
    print(log_text()[-12000:])
    run("systemctl", "--user", "disable", "--now", UNIT, check=False)
    sys.exit(failed)


main()
