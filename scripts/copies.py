"""What ends the extension, and for how long nothing can be read."""
import os, shutil, subprocess, sys, threading, time
resource, mount, pictures = sys.argv[1:]
LS = "/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
APP, COPY, IMAGE = "/Applications/CodexFoldFSKit.app", os.path.expanduser("~/Downloads/CodexFoldFSKit.app"), os.path.expanduser("~/app.dmg")
VOLUME, INSIDE = "/Volumes/CodexFoldTest", "/Volumes/CodexFoldTest/CodexFoldFSKit.app"
def sh(*a): return subprocess.run(a, capture_output=True, text=True)
def must(*a):
    result = sh(*a); assert result.returncode == 0, (a, result.stdout, result.stderr)
def mounted(): return f" on {mount} " in sh("mount").stdout
def pids(): return sorted(sh("pgrep", "-x", "CodexFoldFSKitModule").stdout.split())
def do_mount():
    begin, said = time.time(), []
    while time.time() - begin < 30:
        result = sh("perl", "-e", "alarm 30; exec @ARGV", "mount", "-F", "-o", "nobrowse", "-t", "codexfoldnative", resource, mount)
        if result.returncode == 0 and mounted():
            if said: print(f"   mounted after {time.time() - begin:.1f} s, before that {said}", flush=True)
            return
        said.append((result.returncode, result.stderr.strip()[-90:])); time.sleep(0.3)
    raise TimeoutError(f"no mount in 30 s: {len(said)} times, {said[0]}, {said[-1]}")
class Reader:
    """Reads a file all the time, as Codex would, and notes when it got no answer."""
    def __init__(self):
        self.last, self.error, self.going = time.time(), None, True
        threading.Thread(target=self.run, daemon=True).start()
    def run(self):
        n = 0
        while self.going:
            n += 1
            try:
                assert open(f"{mount}/sessions/read.bin", "rb").read() == b"r" * 9000
                try: os.stat(f"{mount}/sessions/absent-{time.time_ns()}")
                except FileNotFoundError: pass
                self.last = time.time()
            except OSError as error:
                self.error = self.error or (time.time(), repr(error)[:60])
            time.sleep(0.02)
def clean():
    for folder in (APP, COPY, INSIDE): sh("pkill", "-9", "-f", folder + "/Contents/MacOS/")
    sh("umount", "-f", mount); sh("pkill", "-9", "-x", "CodexFoldFSKitModule"); sh(LS, "-u", COPY); sh("hdiutil", "detach", "-force", VOLUME)
    shutil.rmtree(COPY, ignore_errors=True); shutil.rmtree(os.path.expanduser("~/.Trash/CodexFoldFSKit.app"), ignore_errors=True); time.sleep(4)
def copy(): must("ditto", APP, COPY)
def register(path): must(LS, "-f", "-R", "-trusted", path)
def case(name, *how, **more):
    try: one(name, *how, **more)
    except Exception as error: print(f"   {time.strftime('%T')} {name}: FAILED {error!r}"[:400], flush=True)
def one(name, do, before=None, mount_last=False):
    clean()
    if before: before()
    if mount_last: do(); do_mount()
    else: do_mount(); time.sleep(2)
    old, reader = pids(), Reader(); time.sleep(0.3)
    stamp, begin = time.strftime("%T"), time.time()
    if not mount_last: do()
    gone = None
    while time.time() - begin < 9 and gone is None:
        if not mounted(): gone = time.time() - begin
        time.sleep(0.05)
    reader.going = False
    said = f"GONE after {gone:.1f} s, last answer after {reader.last - begin:.1f} s, first error {reader.error and (round(reader.error[0] - begin, 1), reader.error[1])}" if gone is not None else "still there"
    print(f"   {stamp} {name}: {said}, processes {old} -> {pids()}", flush=True)
def both(*steps): return lambda: [step() for step in steps]
os.makedirs(os.path.dirname(COPY), exist_ok=True)
folder = os.path.expanduser("~/image"); must("ditto", APP, folder + "/CodexFoldFSKit.app")
must("hdiutil", "create", "-volname", "CodexFoldTest", "-srcfolder", folder, IMAGE); shutil.rmtree(folder); sh(LS, "-u", folder + "/CodexFoldFSKit.app")
do_mount(); os.makedirs(f"{mount}/sessions", exist_ok=True); open(f"{mount}/sessions/read.bin", "wb").write(b"r" * 9000)
started, trash = time.strftime("%F %T"), os.path.expanduser("~/.Trash/CodexFoldFSKit.app")
known = both(copy, lambda: register(COPY), lambda: time.sleep(3))
for turn in (1, 2):
    print("== round", turn, flush=True)
    case("nothing is done", lambda: None)
    case("the installed App is registered again", lambda: register(APP))
    case("the installed App is opened", lambda: must("open", "-g", APP))
    case("a copy appears", copy)
    case("a copy is registered", lambda: register(COPY), copy)
    case("a copy is opened", lambda: must("open", "-g", COPY), copy)
    case("a known copy is taken off the list", lambda: must(LS, "-u", COPY), known)
    case("a known copy goes to the Trash", lambda: os.rename(COPY, trash), known)
    case("a known copy is deleted", lambda: shutil.rmtree(COPY), known)
    case("a known copy is taken off right before the mount", lambda: must(LS, "-u", COPY), known, mount_last=True)
    case("a copy on a disk image is opened", lambda: must("open", "-g", INSIDE), lambda: must("hdiutil", "attach", IMAGE))
    case("a known disk image is ejected", lambda: must("hdiutil", "detach", "-force", VOLUME),
         both(lambda: must("hdiutil", "attach", IMAGE), lambda: register(INSIDE), lambda: time.sleep(3)))
clean()
with open(f"{pictures}/log.txt", "w") as out:
    subprocess.run(["/usr/bin/log", "show", "--start", started, "--style", "compact", "--predicate",
                    'process IN {"lsd","pkd","fskit_agent","CodexFoldFSKitModule"} OR (process == "launchd" AND eventMessage CONTAINS "codexfold")'], stdout=out)
