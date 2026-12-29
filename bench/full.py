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
def look(p): return (mount / p).read_bytes(), (native / p).read_bytes()
maybe = {}
for i, (p, old) in enumerate(list(content.items())):
    m = mount / p
    kind, sync = ("append", "overwrite", "truncate")[i % 3], (i // 3) % 2 == 0
    added = rng.randbytes(3_000_000); said = []; done = 0
    f = open(m, "ab" if kind == "append" else "r+b", buffering=0)
    try:
        if kind == "truncate": os.ftruncate(f.fileno(), 50_000); old = old[:50_000]; f.seek(50_000)
        if kind == "overwrite": f.seek(1000)
        while done < len(added): done += f.write(added[done:done + 65536])
    except OSError as e: said.append("write " + errno.errorcode[e.errno])
    if sync:
        try: os.fsync(f.fileno()); said.append("fsync ok")
        except OSError as e: said.append("fsync " + errno.errorcode[e.errno])
    try: f.close()
    except OSError as e: said.append("close " + errno.errorcode[e.errno])
    seen, stored = look(p)
    start = {"append": 200_000, "overwrite": 1000, "truncate": 50_000}[kind]
    maybe[p] = [old[:start] + added[:n] + (old[start + n:] if kind == "overwrite" else b"") for n in range(0, done + 1, 65536)] + [content[p]]
    # A failed write may have reached the end of the file as it was before.
    if kind == "overwrite": maybe[p].append(old[:start] + added[:len(old) - start])
    kinds = lambda b: next((f"after {n * 65536} new bytes" if n * 65536 <= done else "as before" for n, v in enumerate(maybe[p]) if v == b), "SOMETHING ELSE") if b != (maybe[p][-1] if kind == "overwrite" else b"") else "up to the old end"
    print(f"{kind:9} written {done:8} said {said}: mount {kinds(seen)}, stored {kinds(stored)}", flush=True)
    wrong += "SOMETHING" in kinds(seen) + kinds(stored)
    maybe[p].append(None); content[p] = (seen, stored)
time.sleep(2)
for p in content:
    seen, stored = look(p); print(p.name, "2 s later: same" if seen == stored else "2 s later: DIFFERENT", "mount changed" if seen != content[p][0] else "", "stored changed" if stored != content[p][1] else "", flush=True)
filler.unlink(); time.sleep(3); print("free", free())
for p in content:
    seen, stored = look(p); same = seen == stored
    print(p.name, "with room again:", "same" if same else "DIFFERENT", "explained" if seen in maybe[p] and stored in maybe[p] else "NOT EXPLAINED", flush=True)
    with open(mount / p, "ab", buffering=0) as f: f.write(b"after\n"); os.fsync(f.fileno())
    now, there = look(p); ok = now == there and now.endswith(b"after\n") and now[:-6] in maybe[p]
    print("   after one more write:", "right" if ok else f"WRONG, same {now == there}", flush=True); wrong += not ok
print("RESULT full disk: wrong", wrong); sys.exit(wrong != 0)
