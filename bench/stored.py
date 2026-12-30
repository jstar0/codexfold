"""Exercise the second fold of a stored .zst on a fresh Linux FUSE mount."""
import errno
import json
import os
from pathlib import Path
import sys
import tempfile
from time import monotonic, sleep

from pressure import Service, compare, describe, ordinary_directory, run, wait_for


def marked(path):
    try:
        return bool(os.getxattr(path, "user.codexfold.native-zst"))
    except OSError as error:
        if error.errno not in (errno.ENODATA, errno.ENOENT):
            raise
        return False


def main():
    if sys.platform != "linux" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("Use a disposable GitHub Linux runner.")
    binary = Path(sys.argv[1]).resolve(strict=True)
    plain, compressed = [Path(arg).read_bytes() for arg in sys.argv[2:]]
    if len(compressed) < 16384 or compressed[:4] != bytes.fromhex("28b52ffd"):
        raise AssertionError("unexpected generated zstd frame")
    home = Path(tempfile.mkdtemp(prefix="stored-zst-"))
    os.environ["CODEX_HOME"] = str(home)
    seed = home / "sessions" / "twin.jsonl"
    archive = Path("archived_sessions", "generated.jsonl.zst")
    packed = home / archive
    native = home / "fold-native" / archive
    seed.parent.mkdir()
    packed.parent.mkdir()
    seed.write_bytes(plain)
    files = {seed: plain, packed: compressed}
    service = Service(binary, home)
    progress = service.store / "enrollment" / "status.json"

    def status():
        if service.process.poll() is not None:
            raise RuntimeError("service exited")
        return json.loads(progress.read_bytes())

    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("fold the twin", lambda: service.counts()[:2] == (1, 0))
        compare({seed: plain})
        with packed.open("xb") as handle:
            handle.write(compressed)
            handle.flush()
            os.fsync(handle.fileno())
        compare(files)
        if native.read_bytes() != compressed:
            raise AssertionError("native file did not start with the generated frame")
        print("Twin stored. Generated frame", describe(compressed))
        began = monotonic()
        while not marked(native):
            if monotonic() - began > 780:
                raise TimeoutError(f"not stored after 13 min: {status()}")
            status()
            sleep(0.2)
        wait_for("release native blocks", lambda: native.read_bytes() == bytes(len(compressed)), 5)
        compare(files)
        print("Marked and zero-filled behind the mount, mounted bytes exact after",
              round(monotonic() - began, 2), "seconds")
        # Discard the first completion, as it could belong to an earlier scan.
        ticks = set()
        last = status().get("next_check_at")
        end = monotonic() + 100
        while len(ticks) < 4:
            info = status()
            stamp = info.get("next_check_at")
            if monotonic() > end or info.get("last_error"):
                raise RuntimeError(f"ordinary round failed: {info}")
            if info["phase"] == "idle" and stamp and stamp != last and stamp not in ticks:
                ticks.add(stamp)
                print("Ordinary completion", stamp, "marked", marked(native), "states", service.counts()[0])
            sleep(0.1)
        service.stop(crash=True)
        service.start(folding=False)
        actual = packed.read_bytes()
        print("After SIGKILL and restart", describe(actual), "all-zero", actual == bytes(len(compressed)),
              "marked", marked(native), "states", service.counts()[0], "twin exact", seed.read_bytes() == plain)
        compare(files)
        if not marked(native) or service.counts()[0] != 1:
            raise AssertionError("compressed file no longer stored under its original marker")
        result = run(binary, "fs", "restore-all", "--apply", timeout=300)
        print(result)
        if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(result.split()):
            raise AssertionError("incomplete restore")
        compare(files)
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        if not all(ordinary_directory(p.parent) for p in files) or marked(packed):
            raise AssertionError("left mount or marker behind")
        compare(files)
        print("Stored .zst: PASS, both ordinary files match after deactivation")
    finally:
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    main()
