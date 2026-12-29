"""A program that reads the health file again and again while the service is
killed and started. How soon does it see the new service? And an ordinary file
that changes behind the mount, read the same way."""
import collections, os, subprocess, sys, threading, time
from pathlib import Path
binary, w, res, rounds = sys.argv[1], Path(sys.argv[2]), sys.argv[3], int(sys.argv[4])
mount, native = w / "mount", w / "native"
log = open("restart-serve.log", "ab", buffering=0)

def serve():
    return subprocess.Popen([binary, "fs", "serve", "--apply", "--canonical-namespace", "--frontend", "native-fskit", "--codex-home", str(w / "home"), "--store", str(w / "store"),
                             "--mount", str(mount), "--native-root", str(native), "--fskit-resource", res], stdout=log, stderr=log)

def wait_for_change(path, before, pause, limit):
    """Reads without a break until the content is not `before` any more."""
    began, reads = time.time(), 0
    while time.time() < began + limit:
        try: now = path.read_bytes()
        except OSError: now = before
        reads += 1
        if now != before: return round(time.time() - began, 2), reads, now
        time.sleep(pause)
    return None, reads, before

subprocess.run(["pkill", "-9", "-f", "fs serve"]); time.sleep(1)
service = serve(); time.sleep(4)
health = mount / ".codexfold-health"
stuck = 0
for pause in (0.1, 0.01):
    took, never, ours, wrong = [], 0, [], 0
    for n in range(rounds):
        current = subprocess.run(["./identity", str(mount)], capture_output=True).stdout
        before = health.read_bytes(); end = time.time() + 1.5
        while time.time() < end: health.read_bytes(); time.sleep(pause)
        service.kill(); service.wait(); service = serve()
        # A second program keeps reading in the plain way all the time.
        plain = {}
        reader = threading.Thread(target=lambda: plain.update(said=wait_for_change(health, before, pause, 6))); reader.start()
        began, own = time.time(), current
        while own in (current, b"") and time.time() < began + 6:
            own = subprocess.run(["./identity", str(mount)], capture_output=True).stdout
        if own in (current, b""): wrong += 1
        else: ours.append(round(time.time() - began, 2))
        reader.join(); after, reads, now = plain["said"]
        if after is None:
            never += 1
        else: took.append(after)
    stuck += wrong
    print(f"RESULT CodexFold's own reader, with the other one every {pause} s: {rounds} restarts, new after {sorted(ours)[len(ours) // 2] if ours else '-'} s in the middle and {max(ours, default='-')} s at most, old or nothing for 6 s: {wrong}", flush=True)
    print(f"RESULT plain reader every {pause} s: {rounds} restarts, new after {sorted(took)[len(took) // 2] if took else '-'} s in the middle and {max(took, default='-')} s at most, still old after 6 s: {never}", flush=True)

folder = Path("sessions/2034/01/02"); (native / folder).mkdir(parents=True, exist_ok=True)
said = collections.Counter(); took = []
for n in range(rounds):
    seen, real = mount / folder / f"f{n}", native / folder / f"f{n}"
    old, new = b"old %03d\n" % n * 500, b"new %03d\n" % n * 500
    real.write_bytes(old); end = time.time() + 10
    while time.time() < end:
        try:
            if seen.read_bytes() == old: break
        except OSError: pass
        time.sleep(0.05)
    end = time.time() + 1
    while time.time() < end: seen.read_bytes(); time.sleep(0.05)
    real.write_bytes(new)
    after, reads, now = wait_for_change(seen, old, 0.05, 10)
    said["still old after 10 s" if after is None else "new" if now == new else "NEITHER"] += 1
    if after is not None: took.append(after)
print("RESULT an ordinary file changed behind the mount, read every 0.05 s:", dict(said), "at most", max(took, default="-"), "s", flush=True)
service.kill(); sys.exit(stuck > 0)
