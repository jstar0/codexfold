"""Check that ordinary folding leaves an already stored Codex frame alone."""
import errno
import json
import os
from pathlib import Path
import sys
import tempfile
from time import monotonic

from pressure import Service, compare, describe, ordinary_directory, run, wait_for


def marked(path):
    try:
        return bool(os.getxattr(path, "user.codexfold.native-zst"))
    except OSError as error:
        if error.errno not in (errno.ENODATA, errno.ENOENT):
            raise
        return False


def ordinary_rounds(service):
    progress = service.store / "enrollment" / "status.json"
    stamps = set()

    def enough():
        if service.process.poll() is not None:
            raise RuntimeError("service exited while waiting for ordinary folding")
        status = json.loads(progress.read_bytes())
        if status.get("last_error"):
            raise RuntimeError(f"ordinary folding failed: {status}")
        stamp = status.get("next_check_at")
        if status["phase"] == "idle" and stamp and stamp not in stamps:
            print("Ordinary folding idle until", stamp)
            stamps.add(stamp)
        # The first value may be old and the next scan may already be in
        # progress at conversion. Require two more completed rounds.
        return len(stamps) >= 4

    wait_for("ordinary folding after storing the frame", enough)


def check(service, seed, packed, native, files):
    service.start()
    run(service.binary, "fs", "namespace", "activate", "--apply")
    wait_for("ordinary twin to fold", lambda: service.counts()[:2] == (1, 0))
    compare({seed: files[seed]})
    with packed.open("xb") as handle:
        handle.write(files[packed])
        handle.flush()
        os.fsync(handle.fileno())
    compare(files)
    if native.read_bytes() != files[packed]:
        raise AssertionError("native file did not start with the generated frame")

    # A matching read without a real conversion would miss the regression.
    began = monotonic()

    def stored():
        if service.process.poll() is not None:
            raise RuntimeError("service exited before storing the frame")
        return marked(native)

    wait_for("stored .zst marker", stored, timeout=780)
    wait_for("released native data", lambda: native.read_bytes() == bytes(len(files[packed])), timeout=5)
    compare(files)
    print("Stored after", round(monotonic() - began, 2), "seconds:", describe(files[packed]))
    ordinary_rounds(service)
    service.stop(crash=True)
    service.start(folding=False)
    compare(files)
    if not marked(native) or service.counts()[0] != 1:
        raise AssertionError("ordinary folding replaced the stored frame")
    restored = run(service.binary, "fs", "restore-all", "--apply", timeout=300)
    print(restored)
    if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
        raise AssertionError("incomplete restore")
    compare(files)
    service.stop()
    run(service.binary, "fs", "namespace", "deactivate", "--apply")
    if not all(ordinary_directory(p.parent) for p in files) or marked(packed):
        raise AssertionError("left a mount or marker behind")
    compare(files)


def main():
    if (sys.platform != "linux" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted"
            or os.environ.get("GITHUB_ACTIONS") != "true"):
        raise SystemExit("Use a disposable GitHub Linux runner.")
    home = Path(tempfile.mkdtemp(prefix="stored-zst-"))
    os.environ["CODEX_HOME"] = str(home)
    seed = home / "sessions" / "twin.jsonl"
    packed = home / "archived_sessions" / "generated.jsonl.zst"
    native = home / "fold-native" / packed.relative_to(home)
    seed.parent.mkdir()
    packed.parent.mkdir()
    frame = home / "frame"
    run("go", "run", Path(__file__).with_name("generate_zst.go"), seed, frame)
    files = {seed: seed.read_bytes(), packed: frame.read_bytes()}
    service = Service(Path(sys.argv[1]).resolve(strict=True), home)
    result = {}
    try:
        check(service, seed, packed, native, files)
        result["stored_zst"] = True
        print("Stored .zst and twin match after restart, restore and deactivation.")
    finally:
        try:
            if service.process is not None and service.process.poll() is None:
                service.stop()
        finally:
            result.update(kills=service.kills, retained=service.retained, deferred=service.deferred)
            Path("measurements.json").write_text(json.dumps(result))


if __name__ == "__main__":
    main()
