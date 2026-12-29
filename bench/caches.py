"""What makes macOS 26 look again at a file that changed behind the mount?"""
import ctypes, mmap, os, sys, time
from pathlib import Path
mount, native = Path(sys.argv[1]), Path(sys.argv[2])
folder = Path("sessions/2030/01/02"); (native / folder).mkdir(parents=True, exist_ok=True)
libc = ctypes.CDLL(None, use_errno=True)

def drop(path):
    size = os.path.getsize(path)
    if not size: return
    fd = os.open(path, os.O_RDONLY)
    m = mmap.mmap(fd, size, mmap.MAP_SHARED, mmap.PROT_READ)
    address = ctypes.addressof(ctypes.c_char.from_buffer(m)) if False else None
    libc.mmap.restype = ctypes.c_void_p
    libc.mmap.argtypes = [ctypes.c_void_p, ctypes.c_size_t, ctypes.c_int, ctypes.c_int, ctypes.c_int, ctypes.c_longlong]
    a = libc.mmap(None, size, 1, 1, fd, 0)
    libc.msync.argtypes = [ctypes.c_void_p, ctypes.c_size_t, ctypes.c_int]
    r = libc.msync(a, size, 0x0002)  # MS_INVALIDATE
    libc.munmap.argtypes = [ctypes.c_void_p, ctypes.c_size_t]; libc.munmap(a, size); m.close(); os.close(fd)
    if r: print("   msync", os.strerror(ctypes.get_errno()))

def times(m, n): s = os.stat(n); os.utime(m, ns=(s.st_atime_ns, s.st_mtime_ns))
def mode(m, n): os.chmod(m, 0o600)
def cut(m, n): os.truncate(m, os.path.getsize(n))
def rw(m, n): os.close(os.open(m, os.O_RDWR))
def there_and_back(m, n): os.rename(m, str(m) + ".x"); os.rename(str(m) + ".x", m)
def listing(m, n): os.listdir(m.parent)
ways = {"nothing": lambda m, n: None, "times": times, "mode": mode, "truncate to its size": cut, "open for writing": rw,
        "msync": lambda m, n: drop(m), "times + msync": lambda m, n: (times(m, n), drop(m)), "truncate + msync": lambda m, n: (cut(m, n), drop(m)),
        "mode + msync": lambda m, n: (mode(m, n), drop(m)), "rename there and back": there_and_back, "list the folder": listing}
def tell(m, want):
    try: got = m.read_bytes()
    except OSError as e: return f"{e!r}"
    return "right" if got == want else f"WRONG ({len(got)} bytes, size {os.path.getsize(m)}, starts {got[:6]})"
for k, change in enumerate(["same size", "longer", "shorter"]):
    for i, (name, way) in enumerate(ways.items()):
        f = folder / f"c{k}-{i}.bin"; n, m = native / f, mount / f
        n.write_bytes(b"old" * 20000); time.sleep(0.1)
        first = tell(m, b"old" * 20000)
        with open(n, "r+b") as h: h.write(b"new" * (30000 if change == "longer" else 20000))
        if change == "shorter": os.truncate(n, 9000)
        want = n.read_bytes(); time.sleep(1.2)
        try: way(m, n)
        except OSError as e: print("  ", name, repr(e))
        print(f"{change:10} {name:24} before: {first}, after: {tell(m, want)}", flush=True)
for name, way in {"nothing": lambda m: None, "stat": lambda m: os.path.exists(m), "unlink": lambda m: os.unlink(m), "list": lambda m: os.listdir(m.parent),
                  "open": lambda m: os.open(m, os.O_RDONLY), "mode": lambda m: os.chmod(m, 0o600), "rename": lambda m: os.rename(m, str(m) + ".y")}.items():
    f = folder / f"gone-{name}.bin"; n, m = native / f, mount / f
    n.write_bytes(b"old" * 10); time.sleep(0.1); m.read_bytes(); n.unlink(); time.sleep(1.2)
    try: said = way(m)
    except OSError as e: said = repr(e)
    print(f"removed    {name:24} said {said}; still there: {os.path.exists(m)}, listed: {m.name in os.listdir(m.parent)}", flush=True)
