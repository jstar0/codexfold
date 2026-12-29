"""A file that is only ever replaced must open at any moment and hold one whole
version. Then: how many files does the App keep open after many deletions?"""
import collections, errno, os, subprocess, sys, time
from pathlib import Path
folder = Path(sys.argv[1]) / "sessions/2033/01/02"
if len(sys.argv) > 3:
    end, said, p = time.time() + float(sys.argv[2]), collections.Counter(), folder / "one.jsonl"
    if sys.argv[3] == "writer":
        while time.time() < end:
            n = said["replaced"] + 1; q = folder / "one.new"
            q.write_bytes(f"{n:015d}\n".encode() * (4096 if n % 2 else 300)); os.replace(q, p); said["replaced"] = n
    while sys.argv[3] == "reader" and time.time() < end:
        try: fd = os.open(p, os.O_RDONLY)
        except OSError as e: said["open " + errno.errorcode[e.errno]] += 1; continue
        try:
            data = os.read(fd, 1 << 17); n = int(data[:15] or -1); said["opened"] += 1
            if data != f"{n:015d}\n".encode() * (4096 if n % 2 else 300): said["not one whole version"] += 1
        except (OSError, ValueError) as e: said["read " + str(e)[:40]] += 1
        os.close(fd)
    print(sys.argv[3], dict(said), flush=True); sys.exit(0)
folder.mkdir(parents=True, exist_ok=True); (folder / "one.jsonl").write_bytes(f"{0:015d}\n".encode() * 300)
programs = [subprocess.Popen([sys.executable, __file__, sys.argv[1], sys.argv[2], r], stdout=subprocess.PIPE, text=True) for r in ["writer"] + ["reader"] * 5]
total = collections.Counter()
for p in programs: total.update(eval(p.communicate()[0].split(" ", 1)[1]))
print("RESULT replace:", dict(total), flush=True)
def held():
    if not os.environ.get("GITHUB_ACTIONS"): return "only counted on GitHub's machines"
    pids = subprocess.run(["pgrep", "-x", "CodexFoldFSKitModule"], capture_output=True, text=True).stdout.split()
    counts = []
    for pid in pids + subprocess.run(["pgrep", "-x", "codexfold"], capture_output=True, text=True).stdout.split():
        counts.append(len(subprocess.run(["sudo", "lsof", "-n", "-p", pid], capture_output=True, text=True).stdout.splitlines()))
    return counts
print("RESULT descriptors of the App and the service after replacing:", held(), flush=True)
for opened in (False, True):
    many = folder / "many"; many.mkdir()
    names = [many / f"{n}.jsonl" for n in range(2000)]
    for n in names: n.write_bytes(b"x" * 5000)
    if opened:
        for n in names: n.read_bytes()
    before = held(); t = time.time()
    for n in names: os.unlink(n)
    took = time.time() - t; after = held(); time.sleep(3); later = held(); many.rmdir()
    print(f"RESULT 2000 files deleted, read before: {opened}: {took / 2:.3f} ms each, descriptors before {before}, right after {after}, 3 s later {later}", flush=True)
