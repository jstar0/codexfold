import ctypes, os, subprocess, sys, time
libc = ctypes.CDLL(None, use_errno=True)
resource, mount, shots = sys.argv[1:]
DONTBROWSE, UPDATE = 0x00100000, 0x00010000
class Statfs(ctypes.Structure):
    _fields_ = [("bsize", ctypes.c_uint32), ("iosize", ctypes.c_int32), ("blocks", ctypes.c_uint64), ("bfree", ctypes.c_uint64),
                ("bavail", ctypes.c_uint64), ("files", ctypes.c_uint64), ("ffree", ctypes.c_uint64), ("fsid", ctypes.c_int32 * 2),
                ("owner", ctypes.c_uint32), ("type", ctypes.c_uint32), ("flags", ctypes.c_uint32), ("subtype", ctypes.c_uint32),
                ("name", ctypes.c_char * 16), ("on", ctypes.c_char * 1024), ("source", ctypes.c_char * 1024), ("ext", ctypes.c_uint32), ("rest", ctypes.c_uint32 * 7)]
def stat():
    s = Statfs(); f = getattr(libc, "statfs$INODE64", None) or libc.statfs
    assert f(mount.encode(), ctypes.byref(s)) == 0
    return s
def tell(what):
    s = stat(); print(f"   {what}: type={s.name.decode()} flags={s.flags:#x} nobrowse={bool(s.flags & DONTBROWSE)}", flush=True)
def sh(*a):
    r = subprocess.run(["perl", "-e", "alarm 90; exec @ARGV", *a], capture_output=True, text=True); print("   $", " ".join(a[:6]), "->", r.returncode, (r.stdout + r.stderr).strip()[-300:], flush=True); return r.returncode
def shot(name):
    time.sleep(3); subprocess.run(["screencapture", "-x", f"{shots}/{name}.png"])
def again(*options):
    sh("umount", mount); time.sleep(1); return sh("mount", *options, resource, mount)

def flags():
    for name in ("", "sessions"):
        try: print(f"   flags of /{name}:", hex(os.stat(f"{mount}/{name}").st_flags), flush=True)
        except OSError as error: print(f"   /{name}:", error, flush=True)

sh("defaults", "write", "com.apple.finder", "ShowExternalHardDrivesOnDesktop", "-bool", "true")
for name, options in (("1-plain", []), ("2-nobrowse", ["-o", "nobrowse"])):
    print("==", name)
    if os.path.ismount(mount): sh("umount", mount); time.sleep(1)
    sh("mount", "-F", *options, "-t", "codexfoldnative", resource, mount); tell("now"); flags()
    sh("osascript", "-e", 'tell application "Finder" to close every window')
    sh("open", "-a", "Finder", "/Applications"); time.sleep(4)
    sh("osascript", "-e", 'tell application "Finder" to set sidebar width of front Finder window to 260')
    sh("osascript", "-e", 'tell application "Finder" to set bounds of front Finder window to {60, 60, 900, 740}'); time.sleep(3)
    shot(name + "-window")
    sh("open", "computer:///"); time.sleep(3); shot(name + "-computer")
