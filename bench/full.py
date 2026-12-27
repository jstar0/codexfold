"""Writes that do not fit on the disk: does the mount show anything that was not
stored? `rest` looks at the ordinary files afterwards."""
import errno, os, random, subprocess, sys, time
from pathlib import Path
mount, native, volume = map(Path, sys.argv[1:4])
folder = Path("sessions/2030/02/03"); (mount / folder).mkdir(parents=True, exist_ok=True)
rng = random.Random(5); content = {}
def free(): s = os.statvfs(volume); return s.f_bavail * s.f_frsize
for n in range(12):
    p = folder / f"f{n}.bin"; content[p] = rng.randbytes(200_000); (mount / p).write_bytes(content[p])
filler = volume / "filler"
def fill():
    with open(filler, "ab", buffering=0) as f:
        for size in (1 << 20, 1 << 16, 1 << 12):
            while True:
                try: f.write(b"\0" * size)
                except OSError: break
        os.fsync(f.fileno())
print("free", free()); fill(); print("free after filling", free(), flush=True)
wrong = 0
for i, (p, old) in enumerate(list(content.items())):
    m, n = mount / p, native / p
    kind, sync = ("append", "overwrite", "truncate")[i % 3], i % 2 == 0
    added = rng.randbytes(3_000_000); said = []; done = 0
    try:
        with open(m, "ab" if kind == "append" else "r+b", buffering=0) as f:
            if kind == "truncate": os.ftruncate(f.fileno(), 50_000); old = old[:50_000]; f.seek(50_000)
            if kind == "overwrite": f.seek(1000)
            while done < len(added): done += f.write(added[done:done + 131072])
            if sync: os.fsync(f.fileno())
    except OSError as e: said.append(errno.errorcode.get(e.errno, str(e)))
    seen, stored = m.read_bytes(), n.read_bytes()
    base = old if kind != "overwrite" else old[:1000]
    same = seen == stored
    good = stored == old or (stored.startswith(base) and (base + added + b"").startswith(stored)) or (kind == "overwrite" and stored[:1000] == old[:1000])
    wrong += not (same and good)
    print(f"{kind:9} fsync {sync!s:5} written {done:8} said {said} mount {len(seen):8} stored {len(stored):8} same {same} explained {good}", flush=True)
    content[p] = stored
filler.unlink(); time.sleep(1); print("free", free())
for p in content:
    with open(mount / p, "ab", buffering=0) as f: f.write(b"after\n"); os.fsync(f.fileno())
    now = (native / p).read_bytes(); ok = now == content[p] + b"after\n" == (mount / p).read_bytes(); wrong += not ok
print("RESULT full disk: wrong", wrong); sys.exit(wrong != 0)
