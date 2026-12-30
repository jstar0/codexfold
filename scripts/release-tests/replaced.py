"""How long do replaced files stay unfolded? Use only on disposable GitHub runners."""
import os
from pathlib import Path
import random
import sys
import tempfile
from time import monotonic, sleep

from pressure import Service, compare, run, wait_for

if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
    raise SystemExit("only on a disposable GitHub runner")
binary = Path(sys.argv[1]).resolve(strict=True)
home = Path(tempfile.mkdtemp(prefix="fold-replaced-")).resolve()
os.environ["CODEX_HOME"] = str(home)
(home / "archived_sessions").mkdir()
rng = random.Random(7)
files = {}
for i in range(200):
    path = home / "sessions" / f"{i % 12:02}" / f"file-{i:05}.bin"
    path.parent.mkdir(parents=True, exist_ok=True)
    files[path] = rng.randbytes(20000)
    path.write_bytes(files[path])
service = Service(binary, home)


def native():
    return sum(path.is_file() for path in (home / "fold-native").rglob("*.bin"))


service.start()
run(binary, "fs", "namespace", "activate", "--apply")
wait_for("first fold", lambda: service.counts()[0] >= 200 and native() == 0, timeout=300)
for path in files:
    files[path] = rng.randbytes(20000)
    fresh = path.with_suffix(".tmp")
    fresh.write_bytes(files[path])
    os.replace(fresh, path)
began, last = monotonic(), None
while (left := native()) and monotonic() - began < 300:
    if left != last:
        print(f"RESULT {monotonic() - began:.0f} s: {left} of 200 replaced files are not folded", flush=True)
        last = left
    sleep(1)
print(f"RESULT after {monotonic() - began:.0f} s: {left} left", flush=True)
compare(files, service.history)
service.check_store()
compare(files, service.history)
service.stop()
print("RESULT every file is right", flush=True)
