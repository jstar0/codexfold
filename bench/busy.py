"""Deletes and replaces files right after they were closed, from several programs
at once: does the mount ever say that such a file is busy?"""
import collections, errno, os, subprocess, sys, time
from pathlib import Path
if len(sys.argv) == 5:
    mount, name, end = Path(sys.argv[1]), sys.argv[2], time.time() + float(sys.argv[3])
    folder = mount / "sessions/2031/04/05"; folder.mkdir(parents=True, exist_ok=True)
    target, other = folder / f"{name}.jsonl", folder / f"{name}.new"
    said, n = collections.Counter(), 0
    def attempt(what, act):
        begin = time.time()
        try: act(); return True
        except OSError as e: said[f"{what}: {errno.errorcode[e.errno]}"] += 1; time.sleep(0.05); return False
        finally:
            if time.time() - begin > 0.2: said[f"{what}: took more than 0.2 s"] += 1
    while time.time() < end:
        n += 1; data = f"{n}\n".encode() * (1 + n % 3000)
        target.write_bytes(data)
        if n % 3: assert target.read_bytes() == data
        if n % 3 == 2:
            other.write_bytes(b"x" + data)
            if attempt("replace", lambda: os.replace(other, target)): assert target.read_bytes() == b"x" + data
        if attempt("delete", lambda: os.unlink(target)): assert not target.exists()
        elif target.exists(): os.unlink(target)
    print(f"{name}: {n} rounds, {dict(said)}", flush=True); sys.exit()
mount = sys.argv[1]
programs = [subprocess.Popen([sys.executable, __file__, mount, f"p{i}", sys.argv[2], "x"]) for i in range(4)]
codes = [p.wait() for p in programs]
print("RESULT busy:", "all ended well" if not any(codes) else f"ended with {codes}")
