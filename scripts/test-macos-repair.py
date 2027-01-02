#!/usr/bin/env python3
"""Breaks a real mount in several ways and waits for CodexFold to repair it.

Only for GitHub's machines, see install-unsigned-macos-app.sh. launchd runs the
two services of a made-up home the way an installation does."""
import json
import os
from pathlib import Path
import plistlib
import shutil
import signal
import subprocess
import sys
import tempfile
import threading
from time import monotonic, sleep

if os.environ.get("GITHUB_ACTIONS") != "true":
    sys.exit("this test changes the Mac it runs on; it is meant for GitHub's machines")

PROGRAM = Path(sys.argv[1]).resolve(strict=True)
REPAIRS = "--no-repairs" not in sys.argv
LIMIT = 18  # seconds that the backend or the mount may stay silent, in this test
WORK = Path.home() / "codexfold-repair-test"
APP = Path.home() / "Applications/CodexFoldFSKit.app"
HOST = APP / "Contents/MacOS/CodexFoldFSKit"
MODULE = "CodexFoldFSKitModule"
RESOURCE = Path.home() / "Library/Group Containers/group.vip.jstar.codexfold/repair-test"
MOUNT, STORE, NATIVE = WORK / "mount", WORK / "store", WORK / "native"
LSREGISTER = ("/System/Library/Frameworks/CoreServices.framework/Frameworks/"
              "LaunchServices.framework/Support/lsregister")
DOMAIN = f"gui/{os.getuid()}"
SESSION = b"made-up session\n" * 400


def finish(args, timeout):
    """Runs a command and leaves it behind if it hangs in the kernel, which nothing can end."""
    with tempfile.TemporaryFile() as output:
        process = subprocess.Popen([str(a) for a in args], stdout=output, stderr=subprocess.STDOUT)
        end = monotonic() + timeout
        while process.poll() is None and monotonic() < end:
            sleep(0.02)
        if process.poll() is None:
            process.kill()
            return None, b""
        output.seek(0)
        return process.returncode, output.read()


def run(*args, check=True, timeout=60):
    status, output = finish(args, timeout)
    if check and status != 0:
        raise RuntimeError(f"{args}: {status} {output.decode(errors='replace')}")
    return output.decode(errors="replace").strip()


def readable():
    return finish(["/bin/cat", MOUNT / "sessions/one.txt"], 4) == (0, SESSION)


def mounted():
    return str(MOUNT) in run("mount", timeout=10)


def wait_until_readable(limit):
    begin = monotonic()
    while monotonic() - begin < limit:
        if readable():
            return monotonic() - begin
        sleep(0.2)
    return None


def modules():
    return [int(p) for p in run("pgrep", "-x", MODULE, check=False).split()]


def backend():
    return int(run("lsof", "-t", RESOURCE / "daemon.sock"))


def start(name, *arguments):
    plist = WORK / f"{name}.plist"
    plist.write_bytes(plistlib.dumps({
        "Label": f"test.codexfold.{name}", "RunAtLoad": True, "KeepAlive": True, "ThrottleInterval": 2,
        "ProgramArguments": [str(a) for a in (HOST, "--run-helper", PROGRAM, *arguments)],
        "StandardOutPath": str(WORK / f"{name}.log"), "StandardErrorPath": str(WORK / f"{name}.log"),
    }))
    run("launchctl", "bootstrap", DOMAIN, plist)


def forget_extensions():
    run("sudo", "killall", "-9", "fskitd", "fskit_agent", check=False)


def other_copy():
    """A later build, signed for a paid developer. macOS refuses to start its extension here."""
    copy = WORK / "Copy 1/CodexFoldFSKit.app"
    shutil.rmtree(copy.parent, ignore_errors=True)
    run("ditto", APP, copy)
    for info in (copy / "Contents/Info.plist", copy / f"Contents/Extensions/{MODULE}.appex/Contents/Info.plist"):
        values = plistlib.loads(info.read_bytes())
        values["CFBundleVersion"] = "999"
        info.write_bytes(plistlib.dumps(values))
    source = Path(__file__).resolve().parent.parent / "platform/darwin/fskit"
    run("codesign", "--force", "--sign", "-", "--entitlements", source / f"Extension/{MODULE}.entitlements",
        copy / f"Contents/Extensions/{MODULE}.appex")
    run("codesign", "--force", "--sign", "-", "--entitlements", source / "CodexFoldFSKit.entitlements", copy)
    run(LSREGISTER, "-f", "-R", "-trusted", copy)


def take_mount_away():
    # macOS may have done it already, for example with the registration.
    run("umount", "-f", MOUNT, check=False)
    if mounted():
        raise AssertionError("the mount is still there")


def copy_first():
    other_copy()
    take_mount_away()
    forget_extensions()


def unregistered():
    run(LSREGISTER, "-u", APP)
    take_mount_away()
    forget_extensions()


def backend_hangs():
    os.kill(backend(), signal.SIGSTOP)


def extension_hangs():
    for pid in modules():
        try:
            os.kill(pid, signal.SIGSTOP)
        except ProcessLookupError:
            pass  # CodexFold ended it meanwhile.


def extension_killed():
    for pid in modules():
        os.kill(pid, signal.SIGKILL)


def everything():
    other_copy()
    run(LSREGISTER, "-u", APP)
    backend_hangs()
    take_mount_away()
    forget_extensions()


def mend():
    """What a person who knows the cause would do, for a version without repairs."""
    for pid in modules():
        os.kill(pid, signal.SIGKILL)
    os.kill(backend(), signal.SIGKILL)
    run(LSREGISTER, "-u", WORK / "Copy 1/CodexFoldFSKit.app", check=False)
    run(LSREGISTER, "-f", "-R", "-trusted", APP)
    forget_extensions()
    take_mount_away()
    print("  by hand:", wait_until_readable(90), flush=True)


def open_file_keeps_the_mount():
    """A hanging mount stays while a program has a file open, and nothing is lost."""
    path = MOUNT / "sessions/open.txt"
    with path.open("ab", buffering=0) as writer:
        writer.write(b"before\n")
        stopped = modules()
        extension_hangs()
        end = monotonic() + 4 * LIMIT
        status, output = finish([PROGRAM, "fs", "namespace", "activate", "--apply", "--codex-home", WORK / "home",
                                 "--mount", MOUNT, "--native-root", NATIVE], 30)
        if not status or b"did not answer" not in output:
            raise AssertionError(f"a command that looks at a hanging mount: {status} {output!r}")
        while monotonic() < end:
            if not mounted():
                raise AssertionError("the mount was taken away under an open file")
            sleep(1)
        for pid in stopped:
            os.kill(pid, signal.SIGCONT)
        writer.write(b"after\n")
    waited = wait_until_readable(60)
    if waited is None or path.read_bytes() != b"before\nafter\n":
        raise AssertionError(f"after the hang: {waited}, {path.read_bytes()!r}")
    return waited


def mount_type():
    return next((line.split("(")[-1].split(",")[0] for line in run("mount", timeout=10).splitlines()
                 if f" on {MOUNT} (" in line), None)


def status():
    return json.loads((RESOURCE / "status/supervisor.json").read_text())


def wait_for_mount(kind, limit):
    begin = monotonic()
    while monotonic() - begin < limit:
        if mount_type() == kind and readable():
            return monotonic() - begin
        sleep(0.5)
    raise AssertionError(f"no {kind} mount after {limit} s: {run('mount', timeout=10)}")


def without_extension():
    """macOS has no extension to start. The sessions stay usable, this is reported, and the
    extension is used again once it is back and no program has a file open."""
    module = APP / f"Contents/Extensions/{MODULE}.appex"
    module.rename(WORK / module.name)
    run(LSREGISTER, "-f", "-R", "-trusted", APP)
    take_mount_away()
    forget_extensions()
    print(f"  without the extension after {wait_for_mount('nfs', 200):.1f} s", flush=True)
    sleep(3)
    reported = status()
    if reported["state"] != "healthy" or not reported.get("spareSince") or not reported.get("spareReason"):
        raise AssertionError(f"not reported: {reported}")
    print("  reason:", reported["spareReason"], flush=True)
    path = MOUNT / "sessions/spare.txt"
    with path.open("ab", buffering=0) as writer:
        writer.write(b"before\n")
        os.kill(backend(), signal.SIGKILL)
        writer.write(b"while nobody answers\n")
        os.fsync(writer.fileno())
        if (NATIVE / "sessions/spare.txt").read_bytes() != b"before\nwhile nobody answers\n":
            raise AssertionError("a synced write is not there")
        os.kill(run_supervisor(), signal.SIGKILL)  # the next one goes on
        (WORK / module.name).rename(module)
        # Until the next try finds the extension, and the file is still open.
        begin = monotonic()
        while "works again" not in (WORK / "supervisor.log").read_text():
            if monotonic() - begin > 400:
                raise AssertionError("the extension was not found again")
            sleep(1)
        print(f"  the extension is found again after {monotonic() - begin:.1f} s", flush=True)
        sleep(70)
        if mount_type() != "nfs":
            raise AssertionError("the mount was changed under an open file")
        writer.write(b"after\n")
    print(f"  with the extension after {wait_for_mount('codexfold', 90):.1f} s", flush=True)
    sleep(7)
    if status().get("spareSince"):
        raise AssertionError(f"still reported: {status()}")
    if path.read_bytes() != b"before\nwhile nobody answers\nafter\n":
        raise AssertionError(path.read_bytes())


def silent_extension():
    """Every extension that macOS starts hangs at once. macOS says nothing about it, so each
    attempt takes a minute, and the sessions are mounted without the extension all the same."""
    works = threading.Event()

    def freeze():
        while not works.is_set():
            extension_hangs()
            sleep(0.05)

    thread = threading.Thread(target=freeze)
    thread.start()
    try:
        print(f"  a silent extension is given up after {wait_for_mount('nfs', 400):.1f} s", flush=True)
    finally:
        works.set()
        thread.join()
        for pid in modules():
            os.kill(pid, signal.SIGKILL)
    print(f"  with the extension after {wait_for_mount('codexfold', 400):.1f} s", flush=True)


def run_supervisor():
    return int(run("lsof", "-t", RESOURCE / "supervisor.lock").split()[0])


def main():
    for folder in (WORK / "home/sessions", NATIVE / "sessions", MOUNT, RESOURCE):
        folder.mkdir(parents=True, exist_ok=True)
    (NATIVE / "sessions/one.txt").write_bytes(SESSION)
    start("backend", "fs", "serve", "--apply", "--canonical-namespace", "--frontend", "native-fskit",
          "--codex-home", WORK / "home", "--store", STORE, "--mount", MOUNT, "--native-root", NATIVE,
          "--fskit-resource", RESOURCE)
    limit = ["--silence-limit", f"{LIMIT}s"] if REPAIRS else []
    start("supervisor", "fs", "supervise", "--apply", "--resource", RESOURCE, "--mount", MOUNT, *limit)
    first = wait_until_readable(90)
    print("first mount:", first, flush=True)
    failed = first is None
    cases = [take_mount_away, extension_killed, copy_first, unregistered, backend_hangs, extension_hangs, everything]
    chosen = [a for a in sys.argv[2:] if not a.startswith("--")]
    for case in cases if not failed else []:
        if chosen and case.__name__ not in chosen:
            continue
        case()
        waited = wait_until_readable(150 if REPAIRS else 60)
        extensions = run("sh", "-c", f"ps -axo comm= | grep {MODULE}", check=False).splitlines()
        print(f"{case.__name__}: {'stays broken' if waited is None else f'back after {waited:.1f} s'}",
              *sorted({line.split('/Contents/')[0] for line in extensions}), flush=True)
        if waited is None:
            failed = failed or REPAIRS
            if REPAIRS:
                run("pkill", "-QUIT", "-f", "fs supervise", check=False)  # where it stands
                sleep(2)
            mend()
        sleep(LIMIT / 3 + 2)  # a look at the mount that works
    if REPAIRS and first is not None and (not chosen or "open_file" in chosen):
        try:
            print(f"open_file: kept, back after {open_file_keeps_the_mount():.1f} s", flush=True)
        except AssertionError as error:
            print("open_file:", error)
            failed = True
    # The second one takes too long for every change.
    for case in (without_extension, silent_extension):
        if not REPAIRS or first is None or case.__name__ not in (chosen or ["without_extension"]):
            continue
        try:
            print(f"{case.__name__}:", flush=True)
            case()
        except (AssertionError, OSError, RuntimeError) as error:
            print(f"{case.__name__}:", repr(error))
            failed = True
    print("--- supervisor")
    print((WORK / "supervisor.log").read_text()[-60000 if failed else -9000:])
    print("--- backend")
    print((WORK / "backend.log").read_text()[-2500:])
    if failed:
        print(run("/usr/bin/log", "show", "--last", "3m", "--style", "compact", "--predicate",
                  'process IN {"fskitd", "fskit_agent"}', check=False, timeout=120)[-5000:])
    for name in ("supervisor", "backend"):
        run("launchctl", "bootout", f"{DOMAIN}/test.codexfold.{name}", check=False)
    run("umount", "-f", MOUNT, check=False)
    sys.exit(failed)


main()
