#!/usr/bin/env python3
"""Sets CodexFold up through the window of its App on a Mac that never had it.

Then it updates the App, writes every file back and removes everything, the way
docs/install.md and docs/turn-off.md say. At last it installs by command, before
the extension is allowed. Only for GitHub's machines, after
install-unsigned-macos-app.sh has put the App into /Applications."""
import json
import os
from pathlib import Path
import platform
import plistlib
import random
import shutil
import stat
import subprocess
import sys
import tempfile
import threading
from time import monotonic, sleep, time

if os.environ.get("GITHUB_ACTIONS") != "true":
    sys.exit("this test changes the Mac it runs on; it is meant for GitHub's machines")

HOME = Path.home()
APP = Path("/Applications/CodexFoldFSKit.app")
NEW = HOME / "Downloads/CodexFoldFSKit.app"
CODEX = HOME / ".codex"
GROUP = HOME / "Library/Group Containers/group.vip.jstar.codexfold"
SUPPORT = HOME / "Library/Application Support/CodexFold"
PROGRAM = SUPPORT / "codexfold"
PICTURES = Path(os.environ.get("PICTURES", HOME / "setup-pictures"))
PRESSER = Path(tempfile.mkdtemp()) / "press-button"


def run(*args, timeout=300, check=True):
    done = subprocess.run([str(a) for a in args], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=timeout)
    output = done.stdout.decode(errors="replace").strip()
    if check and done.returncode:
        raise RuntimeError(f"{args}: {done.returncode} {output}")
    return output


def step(name):
    print(f"== {name}", flush=True)


def wait_for(what, condition, timeout=120):
    begin = monotonic()
    while not condition():
        if monotonic() - begin > timeout:
            picture("timeout")
            print("   the window has", press("nothing of that name"), flush=True)
            raise TimeoutError(what)
        sleep(0.5)
    print(f"   {what} after {monotonic() - begin:.1f} s", flush=True)


def picture(name):
    PICTURES.mkdir(parents=True, exist_ok=True)
    run("screencapture", "-x", PICTURES / f"{name}.png", check=False)


def press(button):
    """What press-button.swift says about the window that the App has open."""
    said = "no App"
    for process in run("pgrep", "-f", APP / "Contents/MacOS", check=False).split():
        said = run(PRESSER, process, button, timeout=60, check=False)
        if "AXWindow" in said or not said.startswith("missing"):
            break
    return said


def made_up_sessions():
    chance, files = random.Random(7), {}
    for number in range(40):
        line = b'{"made_up": %d, "text": "' % number + chance.randbytes(300).hex().encode() + b'"}\n'
        folder = "archived_sessions" if number % 5 == 0 else f"sessions/2027/01/{number % 3 + 1:02}"
        files[f"{folder}/made-up-{number}.jsonl"] = line * chance.randint(20, 900)
    for name, content in files.items():
        path = CODEX / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(content)
        os.utime(path, (time() - 7200,) * 2)
    return files


def compare(files):
    found = {str(path.relative_to(CODEX)): path.read_bytes()
             for name in ("sessions", "archived_sessions") for path in Path(CODEX, name).rglob("*") if path.is_file()}
    assert found.keys() == files.keys(), found.keys() ^ files.keys()
    assert found == files, [name for name in files if found[name] != files[name]]


def is_set_up():
    return json.loads(run(APP / "Contents/Helpers/codexfold", "setup", "status", "--json"))["active"]


def with_the_extension():
    lines = [line for line in run("mount").splitlines() if f" on {CODEX / 'fold-fs'} " in line]
    assert len(lines) == 1, lines
    # macOS 26 ignores nobrowse. There a hidden root at least keeps the disk off the desktop.
    assert "nobrowse" in lines[0] or platform.mac_ver()[0].startswith("26."), lines
    if "nfs" not in lines[0]:
        assert os.stat(CODEX / "fold-fs").st_flags & stat.UF_HIDDEN, "the Finder shows a disk on the desktop"
    return "nfs" not in lines[0]


class Reader(threading.Thread):
    """Reads one session again and again, as Codex would, and notes every answer."""

    def __init__(self, files):
        super().__init__(daemon=True)
        self.session, self.content = next(iter(files.items()))
        self.answers, self.wrong, self.done = [monotonic()], 0, threading.Event()
        self.start()

    def run(self):
        while not self.done.wait(0.05):
            try:
                self.wrong += (CODEX / self.session).read_bytes() != self.content
                self.answers.append(monotonic())
            except OSError:
                pass

    def pauses(self):
        """The times without an answer that somebody could notice."""
        self.done.set()
        self.join(30)
        assert not self.wrong, f"{self.wrong} times something else was read"
        times = [*self.answers, monotonic()]
        return [round(after - before, 1) for before, after in zip(times, times[1:]) if after - before > 0.3]


def allow_extension(allowed):
    """Stands in for the switch in System Settings. macOS reads its list only when this agent starts."""
    path = HOME / "Library/Group Containers/group.com.apple.fskit.settings/enabledModules.plist"
    identifier = "vip.jstar.codexfold.fskitprofileprobe.module"
    others = [other for other in plistlib.loads(path.read_bytes()) if other != identifier]
    path.write_bytes(plistlib.dumps(others + [identifier] * allowed))
    run("sudo", "killall", "-9", "fskitd", "fskit_agent", check=False)


def remove():
    run("osascript", "-e", 'tell application id "vip.jstar.codexfold.fskitprofileprobe" to quit', check=False)
    print(run(PROGRAM, "fs", "restore-all", "--apply").splitlines()[-1])
    run(PROGRAM, "fs", "service", "stop", "--apply")
    run(PROGRAM, "fs", "namespace", "deactivate", "--apply")
    assert not any((CODEX / name).is_symlink() for name in ("sessions", "archived_sessions"))
    for left in [*HOME.glob("Library/LaunchAgents/*codexfold*"), PROGRAM]:
        left.unlink()
    for left in (APP, HOME / "Applications/CodexFoldFSKit.app", SUPPORT, CODEX / "fold-store", CODEX / "fold-native"):
        if left.exists():
            shutil.rmtree(left)


def numbers():
    """How large the folded sessions were, and what CodexFold takes up now."""
    written = GROUP / "status/storage.json"
    told = json.loads(written.read_text()) if written.exists() else {}
    return told.get("logical_bytes", 0), told.get("physical_bytes", 0)


def folded():
    return json.loads((CODEX / "fold-store/enrollment/status.json").read_text())["managed_count"]


def an_hour_later(sessions):
    """Stands in for the hour in which CodexFold watches that a session does not change."""
    seen, policy = (CODEX / "fold-store/enrollment" / name for name in ("observations.json", "policy.json"))
    watched = lambda: json.loads(seen.read_text())["observations"] if seen.exists() else {}
    wait_for("CodexFold has looked at the sessions", lambda: len(watched()) >= sessions, 420)
    sleep(5)
    notes = {name: note | {"stable_since_unix_nano": note["stable_since_unix_nano"] - 3600 * 10**9} for name, note in watched().items()}
    settings = json.loads(policy.read_text()) if policy.exists() else {
        "version": 1, "enabled": True, "stable_for": "1h0m0s", "archived_only": False, "batch_size": 0}
    for path, content in ((seen, {"version": 1, "observations": notes}), (policy, settings | {"interval": "30s"})):
        changed = path.with_suffix(".new")
        changed.write_text(json.dumps(content))
        changed.replace(path)


def main():
    files = made_up_sessions()
    assert not PROGRAM.exists() and not is_set_up()

    run("xcrun", "swiftc", "-o", PRESSER, Path(__file__).with_name("press-button.swift"))

    step("open the App and press the button")
    run("open", APP)
    wait_for("the window", lambda: "AXWindow" in press("nothing of that name"))
    sleep(4)
    picture("1-before")
    wait_for("the button", lambda: press("Enable CodexFold") == "pressed")
    sleep(1)
    picture("2-working")
    assert not (GROUP / "incident-acknowledgement.json").exists(), "the App reports a fault before CodexFold was set up"
    wait_for("CodexFold is set up", is_set_up, 240)
    sleep(3)
    picture("3-done")
    print(run(PROGRAM, "fs", "service", "status"))
    assert with_the_extension()
    assert all((CODEX / name).is_symlink() for name in ("sessions", "archived_sessions"))
    compare(files)
    wait_for("the last button", lambda: press("Done") == "pressed", 20)

    step("use it")
    name = "sessions/2027/01/01/new.jsonl"
    files[name] = b"made-up and new\n" * 200
    (CODEX / name).write_bytes(files[name])
    wait_for("the sessions are counted", lambda: numbers()[0] > 0, 60)
    sleep(4)
    assert "No folded sessions yet" in press("nothing of that name"), "the window does not say that nothing is folded yet"
    picture("4-nothing-yet")
    an_hour_later(len(files) - 1)
    wait_for("the old sessions are folded", lambda: folded() == len(files) - 1, 600)
    compare(files)
    wait_for("that saves space", lambda: numbers()[1] < numbers()[0], 120)
    print("   before and after, in bytes:", *numbers(), flush=True)
    sleep(4)
    assert "Space saved" in press("nothing of that name"), "the window does not say what was saved"
    picture("5-folded")
    compare(files)

    step("update the App where it is")
    NEW.parent.mkdir(exist_ok=True)
    run("ditto", APP, NEW)
    info = NEW / "Contents/Info.plist"
    values = plistlib.loads(info.read_bytes())
    values["CFBundleVersion"] = "999"
    info.write_bytes(plistlib.dumps(values))
    entitlements = HOME / "app.entitlements"
    entitlements.write_bytes(subprocess.run(["codesign", "-d", "--entitlements", "-", "--xml", APP], check=True, stdout=subprocess.PIPE).stdout)
    run("codesign", "--force", "--sign", "-", "--entitlements", entitlements, NEW)
    command = NEW / "Contents/Helpers/codexfold"
    install = [command, "fs", "service", "install", "--apply", "--frontend", "native-fskit", "--canonical-namespace",
               "--binary", PROGRAM, "--binary-source", command, "--fskit-app-source", NEW]
    reader = Reader(files)
    run(*install)
    sleep(15)
    pauses = reader.pauses()
    print("   times without an answer during the update, in seconds:", pauses, flush=True)
    assert sum(pauses) < 30, pauses
    assert with_the_extension()
    assert plistlib.loads((APP / "Contents/Info.plist").read_bytes())["CFBundleVersion"] == "999"
    assert not (HOME / "Applications/CodexFoldFSKit.app").exists()
    print(run(PROGRAM, "fs", "service", "status"))
    compare(files)

    step("turn it off and remove it")
    remove()
    compare(files)

    step("install it by command, and allow the extension while it waits")
    allow_extension(False)
    said = HOME / "installation.txt"
    with said.open("wb") as output:
        installation = subprocess.Popen([str(part) for part in install], stdout=output, stderr=subprocess.STDOUT)
    if "TeamIdentifier=not set" in run("codesign", "-d", "-vv", NEW):
        # macOS answers only Apps of a known developer. Nobody is asked then, and
        # the service goes on trying.
        sleep(30)
    else:
        wait_for("it asks for the extension", lambda: b"Turn on CodexFold" in said.read_bytes(), 60)
        sleep(5)
    picture("6-settings")
    assert installation.poll() is None, said.read_text()
    assert not (GROUP / "incident-acknowledgement.json").exists(), "the App reports what the removed CodexFold wrote"
    allow_extension(True)
    wait_for("it goes on by itself", lambda: installation.poll() is not None, 180)
    assert installation.returncode == 0, said.read_text()
    assert with_the_extension()
    run(PROGRAM, "fs", "namespace", "activate", "--apply")
    compare(files)
    remove()
    compare(files)
    print("setup: PASS")


main()
