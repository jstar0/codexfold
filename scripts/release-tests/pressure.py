"""Compare generated files across kills, an idle period and removal.

Use only on disposable GitHub runners. We start the exact executable under
test, keep its process handle and kill only that child. No service discovery.
"""
from collections import defaultdict, deque
from hashlib import sha256
import json
import own_test
import os
from pathlib import Path
import random
import stat
import subprocess
import sys
import tempfile
import threading
from time import monotonic, perf_counter_ns, sleep, time_ns

WINDOWS = os.name == "nt"


def run(*args, timeout=180):
    return subprocess.check_output(args, text=True, timeout=timeout).strip()


def wait_for(what, condition, timeout=90):
    end = monotonic() + timeout
    while not condition():
        if monotonic() > end:
            raise TimeoutError(what)
        sleep(0.1)


def read(path):
    try:
        return path.read_bytes()
    except FileNotFoundError:
        return None


def describe(data):
    return "absent" if data is None else f"{len(data)} bytes, sha256 {sha256(data).hexdigest()}"


def compare(files, history=None):
    # A file may be openable by name and absent from the directory listing.
    expected_names = {}
    for path, expected in files.items():
        names = expected_names.setdefault(path.parent, set())
        if expected is not None:
            names.add(path.name)
        actual = read(path)
        if actual != expected:
            if history:
                print("Recent operations", path.name, *history.get(path, ()), sep="\n")
            raise AssertionError(f"{path.name}: expected {describe(expected)}, found {describe(actual)}")
    for directory, names in expected_names.items():
        actual = set(os.listdir(directory))
        if names != actual:
            raise AssertionError(f"directory differs: {sorted(names ^ actual)[:4]}")


def cpu_seconds(pid):
    if WINDOWS:
        return float(run("pwsh", "-NoProfile", "-Command",
                         f"(Get-Process -Id {pid}).CPU.ToString([cultureinfo]::InvariantCulture)"))
    value = run("ps", "-p", str(pid), "-o", "time=")
    return sum(float(part) * 60**i for i, part in enumerate(reversed(value.split(":"))))


class Service:
    def __init__(self, binary, home):
        self.binary, self.home = binary, home
        self.mount, self.store = home / "fold-fs", home / "fold-store"
        self.ready = threading.Event()
        self.kills = 0
        self.retained = self.deferred = 0
        self.kill_times = []
        self.history = defaultdict(lambda: deque(maxlen=6))
        self.process = None
        self.identity = None
        self.command = [binary, "fs", "serve", "--apply", "--canonical-namespace",
                        "--mount", self.mount, "--native-root", home / "fold-native"]

    def start(self, folding=True):
        flags = ["--enrollment-interval=2s", "--enrollment-stable-for=1s"] if folding else []
        self.process = subprocess.Popen(self.command + flags, stderr=subprocess.PIPE,
                                        text=True, errors="replace")
        self.output = threading.Thread(target=self.show_errors, args=(self.process,), daemon=True)
        self.output.start()
        print(f"{time_ns()} started pid {self.process.pid}, after {self.kills} kills")

        def healthy():
            if self.process.poll() is not None:
                raise RuntimeError("service exited during startup")
            try:
                with (self.mount / ".codexfold-health").open("rb") as health:
                    current = health.read()
                    self.volume = own_test.volume_name(health)
            except OSError:
                return False
            if not current.startswith(b"codexfold-") or current == self.identity:
                return False
            self.identity = current
            return True

        wait_for("mount", healthy)
        print(f"{time_ns()} mount ready, pid {self.process.pid}")
        self.ready.set()

    def show_errors(self, process):
        with process.stderr as stream:
            for line in stream:
                if "managed session retained " in line:
                    self.retained += 1
                if "managed session reload deferred" in line:
                    self.deferred += 1
                print(line, end="")

    def event(self, what):
        with open(os.environ["KILL_EVENTS"], "a") as stream:
            print(json.dumps([what, self.process.pid, monotonic()]), file=stream)

    def stop(self, crash=False):
        self.ready.clear()
        if self.process is None:
            return
        if self.process.poll() is not None:
            raise RuntimeError(f"unexpected service exit {self.process.returncode}")
        self.event("stop")
        self.stopping = True
        if crash:
            self.kills += 1
            self.kill_times.append(perf_counter_ns())
            self.process.kill()
            print(f"{time_ns()} kill {self.kills}, pid {self.process.pid}, perf_counter_ns={self.kill_times[-1]}")
        else:
            self.process.terminate()
        try:
            status = self.process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            threading.Thread(target=own_test.open_paths, args=(self.process, self.volume), daemon=True).start()
            status = self.process.wait(timeout=55)
        self.event("exited")
        self.output.join(timeout=10)
        if self.output.is_alive():
            raise TimeoutError("service log did not close")
        print(f"{time_ns()} exited pid {self.process.pid}, status {status}")
        self.process = None
        self.stopping = False
        # TerminateProcess sets the exit status to one on Windows.
        if not crash and status != 0 and not (WINDOWS and status == 1):
            raise RuntimeError(f"service shutdown failed ({status})")

    def counts(self):
        return (len(list(self.store.glob("fs/sessions/*/state.json"))),
                len(list(self.store.glob("fs/snapshots/*/native.jsonl"))),
                len(list(self.store.glob("objects/*/*"))))

    def rest(self, result):
        # Report the work left and CPU use separately. A stable number of
        # files alone does not prove the service stopped using the processor.
        before = self.counts()
        previous = cpu_seconds(self.process.pid)
        began = monotonic()
        last_change = 0
        result["cpu"] = []
        for minute in range(1, 16):
            start = monotonic()
            for _ in range(6):
                sleep(10)
                if self.process.poll() is not None:
                    raise RuntimeError("service exited during idle observation")
                after = self.counts()
                if before != after:
                    last_change = round(monotonic() - began)
                    print(f"{last_change} s: folded/originals/loose {before} -> {after}")
                before = after
            current = cpu_seconds(self.process.pid)
            percent = round(100 * (current - previous) / (monotonic() - start), 1)
            print(f"minute {minute}: folded/originals/loose {after}, CPU {percent}%")
            result["cpu"].append(percent)
            result.update(counts=after, last_change=last_change)
            previous = current
            if minute >= 5 and monotonic() - began - last_change >= 120:
                break

    def check_store(self):
        self.stop()
        # A child finishing its work on Windows may outlive the service.
        # Retry only the refusal to *start* while it still has the lock.
        end = monotonic() + 60
        while True:
            build = subprocess.run([self.binary, "pack", "build", "--store", self.store],
                                   capture_output=True, text=True, timeout=600)
            print(build.stdout, build.stderr, end="")
            if build.returncode == 0:
                break
            busy = build.stderr.strip() == 'error: operation lock is already held: "objects"'
            if not WINDOWS or not busy or monotonic() >= end:
                build.check_returncode()
            sleep(1)
        for command in (("pack", "doctor"), ("doctor",)):
            report = run(self.binary, *command, "--store", self.store, timeout=600)
            print(report)
            if "issues=0" not in report.split():
                raise AssertionError("store verification failed")
        self.start(folding=False)


def recover_read(service, path):
    end = monotonic() + 90
    while monotonic() < end:
        if not service.ready.wait(1):
            continue
        epoch = service.kills
        try:
            result = read(path)
        except OSError:
            sleep(0.1)
            continue
        if service.ready.is_set() and epoch == service.kills:
            return result
    raise TimeoutError(f"read after restart: {path.name}")


def change(rng, service, path, old, leftovers):
    # Each worker has its own files. Only the filesystem can change a file
    # between a successful write and its next comparison.
    operation = rng.choice(["append"] * 6 + ["overwrite", "replace", "truncate", "delete", "read", "read"])
    if old is None:
        operation = "replace"
    if operation == "append":
        extra = rng.randbytes(rng.choice([80, 3000, 40000]))
        new = old + extra
    elif operation == "overwrite":
        at = rng.randrange(len(old) + 1)
        patch = rng.randbytes(rng.choice([1, 500, 2000]))
        new = old[:at] + patch + old[at + len(patch):]
    elif operation == "truncate":
        new = old[:rng.randrange(len(old) + 1)]
    elif operation == "replace":
        new = rng.randbytes(5000)
    else:
        new = None if operation == "delete" else old

    detail = dict(operation=operation, before=describe(old), intended=describe(new))
    service.history[path].append(detail)
    began = detail["start_ns"] = perf_counter_ns()
    try:
        if operation == "append":
            with path.open("ab") as stream:
                stream.write(extra)
                if rng.random() < 0.3:
                    stream.flush()
                    os.fsync(stream.fileno())
                    detail["fsync_ns"] = perf_counter_ns()
        elif operation == "overwrite":
            with path.open("r+b") as stream:
                stream.seek(at)
                stream.write(patch)
        elif operation == "truncate":
            # The Windows path call in Python 3.12 can mistake a positive
            # _chsize_s error for success. The descriptor call checks it.
            with path.open("r+b", buffering=0) as stream:
                os.ftruncate(stream.fileno(), len(new))
        elif operation == "replace":
            temporary = path.with_suffix(".tmp")
            temporary.write_bytes(new)
            os.replace(temporary, path)
            leftovers.pop(temporary, None)
        elif operation == "delete":
            path.unlink()
        else:
            data = path.read_bytes()
            if data != old:
                raise AssertionError(f"{path.name} read {describe(data)}, expected {describe(old)}")
        returned = detail["end_ns"] = perf_counter_ns()
    except OSError as error:
        detail.update(end_ns=perf_counter_ns(), error=repr(error))
        now = recover_read(service, path)
        detail["found"] = describe(now)
        # A close can fail after fsync returned. In that case the entire
        # append must be present. Before sync a prefix is possible.
        allowed = now == old or now == new
        if "fsync_ns" in detail:
            allowed = now == new
        elif now is not None and operation == "append":
            allowed |= now.startswith(old) and new.startswith(now)
        if now is not None and operation == "overwrite" and not allowed:
            allowed = any(now == old[:at] + patch[:n] + old[at+n:] for n in range(len(patch)+1))
        if operation == "replace":
            # A failed rename may leave its source behind. Keep checking it
            # through removal unless this worker uses the same name again.
            scratch = recover_read(service, temporary)
            if scratch is not None and scratch != leftovers.get(temporary) and not new.startswith(scratch):
                raise AssertionError(f"wrong temporary file: {temporary.name}, {describe(scratch)}")
            leftovers[temporary] = scratch
        if not allowed:
            raise AssertionError(f"interrupted {operation} {path.name}: {detail}")
        return now, 1, 0
    if operation in ("delete", "truncate"):
        now = recover_read(service, path)
        if now != new:
            detail.update(found=describe(now), read_ns=perf_counter_ns())
            cut = [t for t in service.kill_times if began < t < returned]
            if WINDOWS and operation == "delete" and now == old and cut:
                print("Interrupted Windows deletion", path.name, detail, "kill_ns", cut)
                return old, 0, 1
            raise AssertionError(f"{path.name} after successful {operation}: {detail}")
    return new, 0, 0


def exercise(service, files, seconds, result):
    stopped = threading.Event()
    errors, totals, extras = [], [], []
    end = monotonic() + seconds

    def writer(index, paths):
        rng = random.Random(50100 + index)
        path = None
        leftovers = {}
        actions = cut = returned = 0
        try:
            while not stopped.is_set() and monotonic() < end:
                if not service.ready.wait(1):
                    continue
                path = rng.choice(paths)
                files[path], interrupted, revived = change(rng, service, path, files[path], leftovers)
                actions += 1
                cut += interrupted
                returned += revived
                sleep(rng.random() * 0.2)
        except Exception as err:
            errors.append(err)
            stopped.set()
            print("Recent operations", path, *service.history.get(path, ()), sep="\n")
        finally:
            totals.append((actions, cut, returned))
            extras.append(leftovers)

    workers = [threading.Thread(target=writer, args=(i, list(files)[i::4]), daemon=True) for i in range(4)]
    for worker in workers:
        worker.start()
    rng = random.Random(501)
    longest = 0
    while not stopped.wait(min(rng.uniform(11, 30), max(0, end - monotonic()))):
        if monotonic() >= end:
            break
        start = monotonic()
        service.stop(crash=True)
        service.start()
        longest = max(longest, monotonic() - start)
    for worker in workers:
        worker.join(timeout=120)
        if worker.is_alive():
            raise TimeoutError("writer did not finish")
    operations, cut, returned = map(sum, zip(*totals))
    result.update(operations=operations, interrupted=cut, returned=returned,
                  kills=service.kills, restart=round(longest, 2))
    print(f"{operations} operations, {cut} interrupted, {returned} interrupted deletions, {service.kills} kills")
    if errors:
        raise errors[0]
    if not service.kills or operations == cut:
        raise AssertionError("no kill or no completed operation")
    for leftovers in extras:
        files.update(leftovers)
    compare(files, service.history)


def ordinary_directory(path):
    info = path.lstat()
    if WINDOWS and info.st_file_attributes & stat.FILE_ATTRIBUTE_REPARSE_POINT:
        return False
    return stat.S_ISDIR(info.st_mode)


def check_mount_probe(service, path):
    # The same relative name off the mount must not be counted.
    off = service.home / "elsewhere" / path.relative_to(service.home)
    off.parent.mkdir(parents=True)
    off.write_bytes(b"control")
    child = subprocess.Popen([sys.executable, "-u", "-c",
                              "import sys,time; x,y=[open(a,'rb') for a in sys.argv[1:]]; print('ready'); time.sleep(40)",
                              path, off], stdout=subprocess.PIPE)
    try:
        assert child.stdout.readline().strip() == b"ready"
        found = own_test.open_paths(child, service.volume)
        print("reported volume", service.volume, "wanted", str(path.relative_to(service.home)))
        if found != [str(path.relative_to(service.home))]:
            print("DIAGNOSTIC MISSED: keep collecting callback PIDs")
    finally:
        child.kill()
        child.wait(10)


def main():
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("Release tests require a disposable GitHub runner.")
    home = Path(tempfile.mkdtemp(prefix="fold-release-"))
    os.environ["CODEX_HOME"] = str(home)
    os.environ["SYNTHETIC_PARENT"] = str(os.getpid())
    print("writer parent PID", os.getpid())
    (home / "archived_sessions").mkdir()
    rng = random.Random(501)
    pieces = [rng.randbytes(1400) for _ in range(200)]
    files = {}
    for i in range(200):
        root = "archived_sessions" if i % 5 == 0 else "sessions"
        path = home / root / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
        path.write_bytes(files[path])
    binary = Path(sys.argv[1]).resolve(strict=True)
    service = Service(binary, home)
    result = {}
    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("first fold", lambda: service.counts()[0] > 0)
        compare(files, service.history)
        check_mount_probe(service, list(files)[1])
        exercise(service, files, 160, result)
        sleep(8)  # Isolate the crash workload from the long idle test.
        compare(files, service.history)
        service.check_store()
        compare(files, service.history)
        restored = run(binary, "fs", "restore-all", "--apply", timeout=600)
        print(restored)
        if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
            raise AssertionError("incomplete restore")
        compare(files, service.history)
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        if not all(ordinary_directory(home / name) for name in ("sessions", "archived_sessions")):
            raise AssertionError("sessions still point to the mount")
        compare(files, service.history)
        print("All generated files match after deactivation.")
        result["verified"] = True
    finally:
        try:
            if service.process is not None and not getattr(service, "stopping", False) and service.process.poll() is None:
                service.stop()
        finally:
            result.update(kills=service.kills, retained=service.retained, deferred=service.deferred)
            Path("measurements.json").write_text(json.dumps(result))


if __name__ == "__main__":
    main()
