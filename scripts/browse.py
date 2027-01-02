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
print("== as now: -F -o nobrowse"); sh("mount", "-F", "-o", "nobrowse", "-t", "codexfoldnative", resource, mount); tell("now"); shot("1-now")
for how in (["-t", "codexfoldnative", "-o", "nobrowse"], ["-F", "-t", "codexfoldnative", "-o", "nobrowse"], ["-F", "-t", "codexfoldnative", "-o", "nobrowse,nodev,nosuid"], ["-F", "-t", "codexfoldnative", "-o", "rdonly,nobrowse"]):
    print("==", *how)
    if again(*how) == 0: tell("after")
print("== plain, then mount -u"); again("-F", "-t", "codexfoldnative"); tell("plain"); sh("mount", "-u", "-o", "nobrowse", mount); tell("after -u")
for name in (stat().name.decode(), "lifs", "codexfold"):
    flags = (stat().flags & 0x0fffffff) | UPDATE | DONTBROWSE
    print(f"== the system call, type {name}, flags {flags:#x}")
    r = libc.mount(name.encode(), mount.encode(), flags, None); print("   returns", r, os.strerror(ctypes.get_errno()) if r else ""); tell("after")
shot("2-after-call")
open(f"{mount}/made-up", "w").write("still writable\n"); print("   writes:", open(f"{mount}/made-up").read().strip())
print("== hidden root"); print("   flags of the root:", oct(os.stat(mount).st_flags)); sh("chflags", "hidden", mount); print("   flags of the root:", oct(os.stat(mount).st_flags)); subprocess.run(["killall", "Finder"]); time.sleep(4); shot("3-hidden-root")
