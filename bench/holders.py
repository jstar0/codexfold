"""Some programs read a file slowly while others delete it, replace it and make a
new one of the same name. Whoever opened a file must see that file to its end."""
import collections, errno, os, random, subprocess, sys, time
from pathlib import Path
if len(sys.argv) == 6:
    folder, role, seed, end = Path(sys.argv[1]) / "sessions/2032/01/02", sys.argv[2], int(sys.argv[3]), time.time() + float(sys.argv[4])
    folder.mkdir(parents=True, exist_ok=True); rng = random.Random(seed); said = collections.Counter(); wrong = 0
    # Every file repeats its own 16 characters, so one read shows whose bytes they are.
    if role == "writer":
        n = 0
        while time.time() < end:
            n += 1; p = folder / f"f{seed}.jsonl"; q = folder / f"f{seed}.new"
            data = f"{seed:03d}-{n:011d}\n".encode() * rng.choice([1, 300, 9000, 40000])
            try:
                if n % 4 == 0: q.write_bytes(data); os.replace(q, p); said["replaced"] += 1
                else: p.write_bytes(data); said["written"] += 1
                time.sleep(rng.choice([0, 0.001, 0.004]))
            except OSError as e: said[errno.errorcode[e.errno]] += 1; wrong += 1
            while n % 4 == 1 and seed != 2:
                try: os.unlink(p); said["deleted"] += 1; break
                except OSError as e: said["delete " + errno.errorcode[e.errno]] += 1; wrong += 1; time.sleep(0.02)
    else:
        while time.time() < end:
            p = folder / f"f{rng.randrange(3)}.jsonl"
            try:
                fd = os.open(p, os.O_RDONLY)
            except OSError as e:
                always = p.name == "f2.jsonl"; wrong += always
                said[("the file that always exists: " if always else "") + "open " + errno.errorcode[e.errno]] += 1; time.sleep(0.001); continue
            said["opened " + p.name] += 1
            seen = set(); inode = at = 0
            try:
                inode = os.fstat(fd).st_ino
                for _ in range(6):
                    part = os.pread(fd, 16 * 2000, at)
                    if not part: break
                    seen |= {part[i:i + 16] for i in range(0, len(part) - 15, 16)}; at += len(part) // 16 * 16
                    time.sleep(rng.choice([0, 0.002, 0.008]))
                said["read"] += 1
            except OSError as e: said["read " + errno.errorcode[e.errno]] += 1; wrong += 1
            finally: os.close(fd)
            # write_bytes empties and fills the same file, so only a mix of a
            # deleted or replaced file with its successor is wrong.
            numbers = sorted(int(s[4:15]) for s in seen if s.strip(b"\0"))
            for a, b in zip(numbers, numbers[1:]):
                if any(k % 4 == 1 for k in range(a, b)) and p.name != "f2.jsonl" or any(k % 4 == 0 for k in range(a + 1, b + 1)):
                    wrong += 1; print("WRONG file mixed", p.name, "inode", inode, numbers, flush=True); break
    print(f"{role} {seed}: {dict(said)} wrong {wrong}", flush=True); sys.exit(wrong != 0)
first = Path(sys.argv[1]) / "sessions/2032/01/02"; first.mkdir(parents=True, exist_ok=True); (first / "f2.jsonl").write_bytes(b"002-00000000000\n")
programs = [subprocess.Popen([sys.executable, __file__, sys.argv[1], role, str(i), sys.argv[2], "x"]) for role, i in [("writer", 0), ("writer", 1), ("writer", 2), ("reader", 10), ("reader", 11), ("reader", 12), ("reader", 13)]]
codes = [p.wait() for p in programs]; print("RESULT holders:", "all as on an ordinary disk" if not any(codes) else f"WRONG {codes}"); sys.exit(any(codes))
