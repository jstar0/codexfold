#!/usr/bin/env python3
"""Sets CodexFold up through the window of its App on a Mac that never had it.

Then it updates the App, writes every file back and removes everything, the way
docs/install.md and docs/turn-off.md say. Only for GitHub's machines, after
install-unsigned-macos-app.sh has put the App into /Applications."""
import json
import os
from pathlib import Path
import plistlib
import random
import shutil
import subprocess
import sys
from time import monotonic, sleep, time

if os.environ.get("GITHUB_ACTIONS") != "true":
    sys.exit("this test changes the Mac it runs on; it is meant for GitHub's machines")

HOME = Path.home()
APP = Path("/Applications/CodexFoldFSKit.app")
NEW = HOME / "Downloads/CodexFoldFSKit.app"
CODEX = HOME / ".codex"
SUPPORT = HOME / "Library/Application Support/CodexFold"
PROGRAM = SUPPORT / "codexfold"
PICTURES = Path(os.environ.get("PICTURES", HOME / "setup-pictures"))
# What a person does in the window, through the accessibility of macOS.
PRESS = '''
tell application "System Events" to tell process "CodexFoldFSKit"
  set seen to ""
  repeat with part in (entire contents of window 1)
    try
      if role of part is "AXButton" then
        set called to {}
        try
          set end of called to name of part
        end try
        try
          set end of called to title of part
        end try
        try
          set end of called to description of part
        end try
        try
          set end of called to value of attribute "AXAttributedDescription" of part as text
        end try
        set AppleScript's text item delimiters to "/"
        set seen to seen & " [" & (called as text) & "]"
        if called contains "%s" then
          if not enabled of part then return "disabled"
          perform action "AXPress" of part
          return "pressed"
        end if
      end if
    end try
  end repeat
  return "missing:" & seen
end tell
'''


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
            print("   buttons", press("nothing of that name"), flush=True)
            raise TimeoutError(what)
        sleep(0.5)
    print(f"   {what} after {monotonic() - begin:.1f} s", flush=True)


def picture(name):
    PICTURES.mkdir(parents=True, exist_ok=True)
    run("screencapture", "-x", PICTURES / f"{name}.png", check=False)


def press(button):
    return run("osascript", "-e", PRESS % button, timeout=60, check=False)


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


def folded():
    numbers = CODEX / "fold-store/fs/status/storage.json"
    return json.loads(numbers.read_text()).get("logical_bytes", 0) if numbers.exists() else 0


def main():
    files = made_up_sessions()
    assert not PROGRAM.exists() and not is_set_up()

    step("open the App and press the button")
    run("open", APP)
    wait_for("the window", lambda: press("nothing of that name").startswith("missing"))
    sleep(4)
    picture("1-before")
    wait_for("the button", lambda: press("Enable CodexFold") == "pressed")
    sleep(1)
    picture("2-working")
    wait_for("CodexFold is set up", is_set_up, 240)
    sleep(3)
    picture("3-done")
    print(run(PROGRAM, "fs", "service", "status"))
    assert all((CODEX / name).is_symlink() for name in ("sessions", "archived_sessions"))
    compare(files)
    wait_for("the last button", lambda: press("Done") == "pressed", 20)

    step("use it")
    name = "sessions/2027/01/01/new.jsonl"
    files[name] = b"made-up and new\n" * 200
    (CODEX / name).write_bytes(files[name])
    wait_for("the old sessions are folded", lambda: folded() > 0, 420)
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
    run(command, "fs", "service", "install", "--apply", "--frontend", "native-fskit", "--canonical-namespace",
        "--binary", PROGRAM, "--binary-source", command, "--fskit-app-source", NEW)
    assert plistlib.loads((APP / "Contents/Info.plist").read_bytes())["CFBundleVersion"] == "999"
    assert not (HOME / "Applications/CodexFoldFSKit.app").exists()
    print(run(PROGRAM, "fs", "service", "status"))
    compare(files)

    step("turn it off and remove it")
    run("osascript", "-e", 'tell application id "vip.jstar.codexfold.fskitprofileprobe" to quit', check=False)
    print(run(PROGRAM, "fs", "restore-all", "--apply").splitlines()[-1])
    run(PROGRAM, "fs", "service", "stop", "--apply")
    run(PROGRAM, "fs", "namespace", "deactivate", "--apply")
    assert not any((CODEX / name).is_symlink() for name in ("sessions", "archived_sessions"))
    compare(files)
    for left in [*HOME.glob("Library/LaunchAgents/*codexfold*"), PROGRAM]:
        left.unlink()
    for left in (APP, SUPPORT, CODEX / "fold-store", CODEX / "fold-native"):
        shutil.rmtree(left)
    compare(files)
    print("setup: PASS")


main()
