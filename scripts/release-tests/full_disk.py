"""Bench only: a small volume of its own that is really full, while programs go on and the service is killed.

full_disk.py PROGRAM VOLUME"""
from collections import Counter
import errno
import os
from pathlib import Path
import random
import shutil
import sys
import threading
from time import gmtime, monotonic, sleep, strftime

import pressure
from pressure import Service, WINDOWS, compare, describe, ordinary_directory, read, run, wait_for

VOLUME = Path(sys.argv[2])
SECONDS = int(os.environ.get("SECONDS_EACH", "180"))


def free():
    return shutil.disk_usage(VOLUME).free


class Hog:
    """Another program that takes every byte that becomes free."""

    def __init__(self):
        self.path = VOLUME / "hog"
        self.file = open(self.path, "ab", buffering=0)
        self.going = threading.Event()
        self.full = 0
        threading.Thread(target=self.run, daemon=True).start()

    def reserve(self, leave):
        size = os.fstat(self.file.fileno()).st_size + free() - leave
        if WINDOWS:
            self.file.truncate(size)
        elif sys.platform == "darwin":
            # macOS refuses to reserve that much at once.
            for piece in range(4096):
                if free() <= leave + (4 << 20):
                    break
                try:
                    self.file.write(b"h" * (4 << 20))
                except OSError:  # what is free is told a little late
                    break
                if piece % 32 == 0:
                    os.fsync(self.file.fileno())
            os.fsync(self.file.fileno())
            if free() < leave // 2:
                self.file.truncate(os.fstat(self.file.fileno()).st_size - leave)
        else:
            os.posix_fallocate(self.file.fileno(), 0, size)
        self.file.seek(0, 2)
        print("free after the large file", free(), flush=True)

    def run(self):
        while True:
            self.going.wait()
            try:
                self.file.write(b"h" * 4096)
            except OSError as error:
                if error.errno != errno.ENOSPC:
                    print("hog", repr(error), flush=True)
                self.full += 1
                sleep(0.02)

    def give(self, size):
        """Somebody makes a little room."""
        self.going.clear()
        sleep(0.1)
        self.file.truncate(os.fstat(self.file.fileno()).st_size - size)
        self.file.seek(0, 2)

    def leave(self):
        self.going.clear()
        sleep(0.1)
        self.file.close()
        self.path.unlink()


slow = []
# The temporary files that each of the four writers left behind. Only that writer touches them.
scratch = [{}, {}, {}, {}]
errors = Counter()
recover = pressure.recover_read
change = pressure.change


def timed_recover(service, path):
    begin, kills = monotonic(), service.kills
    first = None
    while first is None and service.ready.is_set() and kills == service.kills:
        try:
            first = (read(path), None)
        except OSError as error:
            first = (None, error)
    if first and first[1] is not None and service.ready.is_set() and kills == service.kills:
        errors[f"CANNOT BE READ {errno.errorcode.get(first[1].errno)}/{getattr(first[1], 'winerror', None)}"] += 1
        print(f"{strftime('%T', gmtime())} CANNOT BE READ {path.name} {first[1]!r} after {[(h.get('operation'), h.get('error')) for h in service.history.get(path, ())]}", flush=True)
    data = recover(service, path)
    took = monotonic() - begin
    if first and first[1] is not None and service.ready.is_set() and kills == service.kills:
        print(f"{strftime('%T', gmtime())} READ AGAIN {path.name} after {took:.1f} s, free {free()}", flush=True)
    if took > 1 and kills == service.kills:
        slow.append((round(took, 1), path.name))
    return data


def counted_change(rng, service, path, old, leftovers):
    found, interrupted, revived = change(rng, service, path, old, leftovers)
    last = service.history[path][-1]
    errors[f"{last['operation']}: {last['error'].split('(')[0] + last['error'].split('(')[1].split(',')[0] if 'error' in last else 'worked'}"] += 1
    return found, interrupted, revived


pressure.recover_read, pressure.change = timed_recover, counted_change


def exercise(service, files, seconds, kills):
    """pressure.exercise, where the kills are a choice."""
    stopped, failures, end = threading.Event(), [], monotonic() + seconds

    def writer(index, paths):
        rng, path, leftovers = random.Random(service.kills * 1000 + index + seconds), None, scratch[index]
        try:
            while not stopped.is_set() and monotonic() < end:
                if not service.ready.wait(1):
                    continue
                path = rng.choice(paths)
                files[path], _, _ = counted_change(rng, service, path, files[path], leftovers)
                sleep(rng.random() * 0.1)
        except Exception as error:
            failures.append(error)
            stopped.set()
            print("Recent operations", path, *service.history.get(path, ()), sep="\n", flush=True)

    workers = [threading.Thread(target=writer, args=(i, [p for p in files if p.suffix != ".tmp"][i::4]), daemon=True) for i in range(4)]
    for worker in workers:
        worker.start()
    rng = random.Random(77)
    while not stopped.wait(min(rng.uniform(8, 20), max(0, end - monotonic()))) and monotonic() < end:
        if kills:
            begin = monotonic()
            service.stop(crash=True)
            print("free while nothing runs", free(), flush=True)
            start(service)
            print(f"back after {monotonic() - begin:.1f} s, free {free()}", flush=True)
    for worker in workers:
        worker.join(120)
        if worker.is_alive():
            raise TimeoutError("writer did not finish")
    if failures:
        raise failures[0]
    for path in [p for p in files if p.suffix == ".tmp"]:
        del files[path]
    for leftovers in scratch:
        files.update(leftovers)


def patient(what, condition, timeout=90):
    """Windows may not be able to register the mount until there is a little room. The service has to come by itself then."""
    if what != "mount" or not WINDOWS or hog is None or not hog.going.is_set():
        return wait_for(what, condition, timeout)
    try:
        wait_for(what, condition, 25)
    except TimeoutError:
        hog.give(1 << 20)
        begin = monotonic()
        wait_for(what, condition, 60)
        print(f"RESULT no mount without room; by itself {monotonic() - begin:.1f} s after there was 1 MB", flush=True)
        hog.going.set()


pressure.wait_for, hog = patient, None


def start(service):
    """systemd and the supervisor start it again when it ends, so that is no fault in itself."""
    for attempt in range(20):
        try:
            return service.start()
        except RuntimeError as error:
            print("START ENDED", attempt, error, flush=True)
            service.process = None
            sleep(2)
    raise RuntimeError("it does not start on the full disk")


def everything(service, files, when):
    """Every file has to open at once and be complete."""
    late, begin = {}, monotonic()
    for path, expected in files.items():
        first = monotonic()
        while True:
            try:
                data = read(path)
                break
            except OSError as error:
                late.setdefault(path, repr(error))
                if monotonic() - first > 90:
                    raise
                sleep(0.1)
        if data != expected:
            print("Recent operations", *service.history.get(path, ()), sep="\n")
            raise AssertionError(f"{when}: {path.name} is {describe(data)}, expected {describe(expected)}")
    compare(files, service.history)
    print(f"RESULT {when}: {sum(d is not None for d in files.values())} files the same after {monotonic() - begin:.1f} s, "
          f"{len(late)} not at once {list(late.items())[:3]}, free {free()}", flush=True)


def phase(name):
    print(f"RESULT {name}: {dict(sorted(errors.items()))}; slow without a kill: {sorted(slow)[-5:]}", flush=True)
    errors.clear()
    slow.clear()


def main():
    global hog
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
        raise SystemExit("only on a disposable GitHub runner")
    binary, home = Path(sys.argv[1]).resolve(strict=True), VOLUME / "codex"
    os.environ["CODEX_HOME"] = str(home)
    (home / "archived_sessions").mkdir(parents=True)
    rng, files = random.Random(7), {}
    pieces = [rng.randbytes(1400) for _ in range(200)]
    for i in range(200):
        path = home / ("archived_sessions" if i % 5 == 0 else "sessions") / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
        path.write_bytes(files[path])
    service, hog = Service(binary, home), Hog()
    if pressure.MACOS:
        service.resource.mkdir(parents=True, exist_ok=True)
        service.mount.mkdir()
    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("everything is folded", lambda: service.counts()[0] >= 200, timeout=1200)
        service.quiet()
        everything(service, files, "folded, with room")
        exercise(service, files, 30, kills=False)
        phase("with room")
        hog.reserve(24 << 20)
        hog.going.set()
        wait_for("a full disk", lambda: hog.full > 5)
        print("the disk is full, free", free(), flush=True)
        exercise(service, files, SECONDS, kills=False)
        phase("full")
        everything(service, files, "full")
        exercise(service, files, SECONDS, kills=True)
        phase("full, with kills")
        everything(service, files, "full, after the kills")
        service.stop(crash=True)
        start(service)
        everything(service, files, "full, started without room")
        service.stop()
        start(service)
        everything(service, files, "full, stopped and started without room")
        folded = service.counts()
        hog.leave()
        begin = monotonic()
        print("room again, free", free(), "folded/originals/loose", folded, flush=True)
        everything(service, files, "room again")
        late = home / "sessions" / "00" / "late.bin"
        files[late] = b"".join(rng.choices(pieces, k=30))
        late.write_bytes(files[late])
        native = home / "fold-native"
        ordinary = lambda: [p for p, data in files.items() if data and (native / p.relative_to(home)).exists()]
        try:
            wait_for("folding goes on", lambda: not ordinary(), timeout=600)
            print(f"RESULT every file is folded {monotonic() - begin:.0f} s after there was room", flush=True)
        except TimeoutError:
            print("RESULT NOT FOLDED after 10 minutes", len(ordinary()), [p.name for p in ordinary()][:5], flush=True)
        everything(service, files, "folded again")
        exercise(service, files, 60, kills=True)
        phase("with room again")
        service.quiet()
        service.check_store()
        everything(service, files, "store checked")
        restored = run(binary, "fs", "restore-all", "--apply", timeout=600)
        print(restored)
        if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
            raise AssertionError("incomplete restore")
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        if not all(ordinary_directory(home / name) for name in ("sessions", "archived_sessions")):
            raise AssertionError("sessions still point to the mount")
        compare(files, service.history)
        print(f"RESULT turned off, every file the same, {service.kills} kills", flush=True)
    finally:
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    if WINDOWS:
        import windows_stop
        if windows_stop.JOURNAL not in os.environ:
            sys.exit(windows_stop.supervise([sys.executable, "-u", *sys.argv]))
    main()
