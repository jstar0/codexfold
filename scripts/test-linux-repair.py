#!/usr/bin/env python3
"""Lets an installed CodexFold hang in several ways and waits for it to repair itself.

Only for GitHub's machines: it installs the service for the user it runs as.
--no-repairs is for a version that cannot do it, to compare."""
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
LIMIT = 18  # seconds that the service may hang, in this test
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
    """The processes that the service started."""
    try:
        return [int(child) for task in Path(f"/proc/{pid}/task").iterdir()
                for child in (task / "children").read_text().split()]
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


def repaired(name, limit):
    waited = wait_until_same(limit)
    print(f"{name}: {'stays broken' if waited is None else f'back after {waited:.1f} s'}", flush=True)
    return waited is not None


def mend():
    """What a person who knows the cause would do, for a version without repairs."""
    killed()
    print("  by hand:", wait_until_same(90), flush=True)


def again_and_again():
    """Each time that did not help makes the next break longer."""
    times = []
    for _ in range(3):
        until("a service", lambda: service() and watches(service()) and mounted())
        suspend()
        begin, pid = monotonic(), service()
        until("the next service", lambda: service() not in (0, pid), 150)
        times.append(monotonic() - begin)
    print("again_and_again: ended after", *(f"{t:.0f} s" for t in times), flush=True)
    if times[2] < 1.7 * LIMIT:
        raise AssertionError("the break did not become longer")
    if wait_until_same(60) is None:
        raise AssertionError("it did not come back")


def open_file():
    """A mount that hangs stays while a program has a file open, and nothing is lost."""
    name = f"{DAY}/rollout-open.jsonl"
    writer = (HOME / name).open("ab", buffering=0)
    writer.write(b"before\n")
    pid = service()
    suspend()
    end = monotonic() + 4 * LIMIT
    while monotonic() < end:
        if service() != pid or not mounted():
            raise AssertionError("the service was ended under an open file")
        sleep(1)
    os.kill(pid, signal.SIGCONT)
    writer.write(b"after\n")
    (EXPECTED / name).write_bytes(b"before\nafter\n")
    if wait_until_same(60) is None:
        raise AssertionError("it did not go on")
    suspend()
    sleep(2 * LIMIT)
    if service() != pid:
        raise AssertionError("the service was ended under an open file")
    begin = monotonic()
    try:
        writer.close()  # This asks the mount as well, so it waits until the service was ended.
    except OSError as error:
        print("open_file: the program was told", error)
    print(f"open_file: kept, closed after {monotonic() - begin:.1f} s", flush=True)
    if not repaired("open_file, closed", 90):
        raise AssertionError("it did not come back after the file was closed")


def main():
    shutil.rmtree(WORK, ignore_errors=True)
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
        status = Path(f"/proc/{child}/status").read_text()
        print("the watch:", *[line.split(None, 1)[1] for line in status.splitlines() if line.startswith(("VmRSS", "RssAnon"))], flush=True)
    cases = [killed, taken_away, at_work, while_it_starts, while_it_folds, taken_away_and_suspended]
    for case in cases if not failed else []:
        if CHOSEN and case.__name__ not in CHOSEN:
            continue
        case()
        if not repaired(case.__name__, 150 if REPAIRS else 60):
            failed = failed or REPAIRS
            mend()
        sleep(1.5 * LIMIT if REPAIRS else 2)  # It has to work for a while, or the next break is longer.
    for case in (again_and_again, open_file) if REPAIRS else ():
        if CHOSEN and case.__name__ not in CHOSEN:
            continue
        try:
            case()
        except AssertionError as error:
            print(f"{case.__name__}: {error}", flush=True)
            failed = True
            mend()
        sleep(2 * LIMIT)
    if service() and mounted():
        run(PROGRAM, "fs", "restore-all", "--apply", timeout=300)
        run(PROGRAM, "fs", "service", "stop", "--apply")
        run(PROGRAM, "fs", "namespace", "deactivate", "--apply")
        ordinary = not (HOME / "sessions").is_symlink() and not mounted() and same()
        print("turned off:", "every file is the same" if ordinary else "FAILED", flush=True)
        failed = failed or not ordinary
    print("--- service")
    for log in sorted((STORE / "service/logs").glob("*")):
        print(log.name, log.read_text(errors="replace")[-12000:])
    run("systemctl", "--user", "disable", "--now", UNIT, check=False)
    sys.exit(failed)


main()
