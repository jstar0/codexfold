"""Compare generated files across kills, an idle period and removal.

Use only on disposable GitHub runners. We start the exact executable under
test, keep its process handle and kill only that child. No service discovery.
"""
from hashlib import sha256
import json
import os
from pathlib import Path
import random
import subprocess
import sys
import tempfile
import threading
from time import monotonic, sleep, time_ns

MAC = sys.platform == "darwin"
WINDOWS = os.name == "nt"
SEED = int(os.environ.get("FOLD_PRESSURE_SEED", "501"))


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


def compare(files):
    # A file may be openable by name and absent from the directory listing.
    expected_names = {}
    for path, expected in files.items():
        names = expected_names.setdefault(path.parent, set())
        if expected is not None:
            names.add(path.name)
        actual = read(path)
        if actual != expected:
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
        self.mounted = False
        self.process = None
        self.identity = None
        self.command = [binary, "fs", "serve", "--apply", "--canonical-namespace",
                        "--mount", self.mount, "--native-root", home / "fold-native"]
        if MAC:
            group = Path.home() / "Library/Group Containers/group.vip.jstar.codexfold"
            self.resource = group / "release-test"
            self.resource.mkdir(parents=True)
            self.mount.mkdir()
            self.command += ["--frontend=native-fskit", "--fskit-resource", self.resource]

    def start(self, folding=True):
        flags = ["--enrollment-interval=2s", "--enrollment-stable-for=1s"] if folding else []
        self.process = subprocess.Popen(self.command + flags, stderr=subprocess.PIPE,
                                        text=True, errors="replace")
        self.last_error = ""
        self.output = threading.Thread(target=self.show_errors, args=(self.process,), daemon=True)
        self.output.start()
        print(f"{time_ns()} started pid {self.process.pid}, after {self.kills} kills")
        if MAC and not self.mounted:
            wait_for("FSKit descriptor", (self.resource / "descriptor.bin").is_file)
            run("mount", "-F", "-t", "codexfoldnative", self.resource, self.mount)
            self.mounted = True

        previous = self.identity
        history = []
        ready = threading.Event()
        expired = threading.Event()
        read_start = None

        def healthy():
            nonlocal read_start
            while not expired.is_set() and self.process.poll() is None:
                read_start = monotonic()
                try:
                    current = (self.mount / ".codexfold-health").read_bytes()
                except OSError as error:
                    detail = f"errno={error.errno} error={error!r}"
                else:
                    detail = f"old={current == previous} value={current[:128]!r}"
                    if current.startswith(b"codexfold-") and current != previous:
                        self.identity = current
                        ready.set()
                        return
                history.append((time_ns(), round((monotonic()-read_start)*1000, 3), detail))
                read_start = None
                if expired.wait(.1):
                    break

        # The mount can block inside a read. Time out the wait even in that case.
        reader = threading.Thread(target=healthy, daemon=True)
        reader.start()
        reader.join(90)
        if not ready.is_set():
            pending = read_start
            print("HEALTH FAILURE", time_ns(), "pid", self.process.pid, "exit", self.process.poll(),
                  "kills", self.kills, "previous", previous, "completed reads", len(history),
                  "pending read seconds", None if pending is None else monotonic() - pending)
            for when, elapsed, detail in history[-24:]:
                print("HEALTH", when, "read_ms", elapsed, detail)
            print("SUMMARY health attempts", "old", sum(x[2].startswith("old=True") for x in history),
                  "errors", sum(x[2].startswith("errno") for x in history))
            try:
                self.dump_health_failure()
            finally:
                expired.set()
            print("HEALTH polling throughout diagnostics", len(history), "latest", self.identity)
            for delay in (0.5, 2, 5):
                sleep(delay)
                try:
                    print("HEALTH after idle", delay, (self.mount / ".codexfold-health").read_bytes())
                except OSError as err:
                    print("HEALTH after idle", delay, repr(err))
            raise TimeoutError("mount")
        expired.set()
        print(f"{time_ns()} mount ready, pid {self.process.pid}, "
              f"read_ms={(monotonic()-read_start)*1000:.3f}, previous attempts={len(history)}")
        self.ready.set()

    def dump_health_failure(self):
        for component in ("daemon", "frontend"):
            try:
                raw = json.loads((self.resource / "status" / (component + ".json")).read_bytes())
                print("STATUS", component, {k: raw.get(k) for k in
                      ("state", "summary", "pid", "mountID", "generation", "observationSequence")})
            except (OSError, ValueError) as err:
                print("STATUS", component, repr(err))
        try:
            subprocess.run([sys.executable, "-u", str(Path(__file__).with_name("witness.py")),
                            self.home, str(self.process.pid)], timeout=20, check=True)
        except (OSError, subprocess.SubprocessError) as err:
            print("WITNESS FAILURE", repr(err))
        targets = []
        ps = subprocess.run(["/bin/ps", "-axo", "pid=,comm="], capture_output=True, text=True, timeout=10)
        for line in ps.stdout.splitlines():
            parts = line.split(None, 1)
            if len(parts) == 2 and parts[0].isdigit() and Path(parts[1]).name == "CodexFoldFSKitModule":
                targets.append(parts[0])
        print("SAMPLE TARGETS", targets)
        predicate = 'subsystem BEGINSWITH "vip.jstar.codexfold" AND NOT eventMessage BEGINSWITH "lookup failed"'
        commands = [["/usr/bin/sample", pid, "3", "-file", str(self.home / f"module-{pid}.sample")]
                    for pid in (targets or ["CodexFoldFSKitModule"])]
        commands += [["/sbin/mount"],
                     ["/usr/bin/log", "show", "--last", "3m", "--style", "compact", "--predicate", predicate]]
        for args in commands:
            print("DIAGNOSTIC", *args)
            try:
                result = subprocess.run(args, timeout=60, capture_output=True, text=True, errors="replace")
                print("exit", result.returncode, result.stdout, result.stderr, sep="\n")
                if args[0] == "/usr/bin/sample" and Path(args[-1]).is_file():
                    print(Path(args[-1]).read_text(errors="replace"))
            except (OSError, subprocess.TimeoutExpired) as error:
                print("DIAGNOSTIC ERROR", repr(error))

    def show_errors(self, process):
        with process.stderr as stream:
            for line in stream:
                print(line, end="")
                self.last_error = line.strip()

    def stop(self, crash=False):
        self.ready.clear()
        if self.process is None:
            return
        if self.process.poll() is not None:
            raise RuntimeError(f"unexpected service exit {self.process.returncode}")
        if crash:
            self.kills += 1
            print(f"{time_ns()} kill {self.kills}, pid {self.process.pid}")
            self.process.kill()
        else:
            self.process.terminate()
        status = self.process.wait(timeout=60)
        self.output.join(timeout=10)
        if self.output.is_alive():
            raise TimeoutError("service log did not close")
        print(f"{time_ns()} exited pid {self.process.pid}, status {status}")
        self.process = None
        # SIGTERM cancels the FSKit server's context. On Windows terminate
        # ends the process directly, as does kill.
        canceled = MAC and self.last_error == "error: context canceled"
        if not crash and status != 0 and not ((canceled or WINDOWS) and status == 1):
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

    epoch = service.kills
    began = time_ns()
    try:
        if operation == "append":
            with path.open("ab") as stream:
                stream.write(extra)
                if rng.random() < 0.3:
                    stream.flush()
                    os.fsync(stream.fileno())
        elif operation == "overwrite":
            with path.open("r+b") as stream:
                stream.seek(at)
                stream.write(patch)
        elif operation == "truncate":
            os.truncate(path, len(new))
        elif operation == "replace":
            temporary = path.with_suffix(".tmp")
            temporary.write_bytes(new)
            os.replace(temporary, path)
            leftovers.pop(temporary, None)
        elif operation == "delete":
            path.unlink()
            returned = time_ns()
        else:
            data = path.read_bytes()
            if data != old:
                raise AssertionError(f"{path.name} read {describe(data)}, expected {describe(old)}")
    except OSError:
        now = recover_read(service, path)
        # A failed write may have written a prefix. Check both sides of it.
        allowed = now == old or now == new
        if now is not None and operation == "append":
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
            raise AssertionError(f"interrupted {operation} {path.name} at {began}, "
                                 f"kill count {epoch} to {service.kills}, before {describe(old)}, "
                                 f"intended {describe(new)}, found {describe(now)}")
        return now, 1, 0
    if operation == "delete":
        now = recover_read(service, path)
        if now is not None:
            print(f"{path.name} unlink {began} to {returned}, read at {time_ns()}, "
                  f"kill count {epoch} to {service.kills}, before {describe(old)}, found {describe(now)}")
            if WINDOWS and now == old and epoch != service.kills:
                # Windows can report success while a kill interrupts deletion.
                return old, 0, 1
            raise AssertionError(f"deleted file returned: {path.name}")
    return new, 0, 0


def exercise(service, files, seconds, result):
    stopped = threading.Event()
    errors, totals, extras = [], [], []
    end = monotonic() + seconds

    def writer(index, paths):
        rng = random.Random(SEED * 100 + index)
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
        finally:
            totals.append((actions, cut, returned))
            extras.append(leftovers)

    workers = [threading.Thread(target=writer, args=(i, list(files)[i::4]), daemon=True) for i in range(4)]
    for worker in workers:
        worker.start()
    rng = random.Random(SEED)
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
    compare(files)


def main():
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("Release tests require a disposable GitHub runner.")
    home = Path(tempfile.mkdtemp(prefix="fold-release-"))
    os.environ["CODEX_HOME"] = str(home)
    (home / "archived_sessions").mkdir()
    rng = random.Random(SEED)
    pieces = [rng.randbytes(1400) for _ in range(200)]
    files = {}
    for i in range(200):
        root = "archived_sessions" if i % 5 == 0 else "sessions"
        path = home / root / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
        path.write_bytes(files[path])
    binary = Path(sys.argv[1]).resolve(strict=True)
    print("TRACE SEED", SEED, "worker seeds", [SEED * 100 + i for i in range(4)])
    service = Service(binary, home)
    result = {}
    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("first fold", lambda: service.counts()[0] > 0)
        compare(files)
        exercise(service, files, 600, result)
        service.rest(result)
        compare(files)
        service.check_store()
        compare(files)
        restored = run(binary, "fs", "restore-all", "--apply", timeout=600)
        print(restored)
        if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
            raise AssertionError("incomplete restore")
        compare(files)
        if MAC:
            run("umount", service.mount)
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        if any((home / name).is_symlink() for name in ("sessions", "archived_sessions")):
            raise AssertionError("sessions still point to the mount")
        compare(files)
        print("All generated files match after deactivation.")
        result["verified"] = True
    finally:
        result["kills"] = service.kills
        Path("measurements.json").write_text(json.dumps(result))
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    main()
