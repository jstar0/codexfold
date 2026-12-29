"""Compare generated files across kills, an idle period and removal.

Use only on disposable GitHub runners. We start the exact executable under
test, keep its process handle and kill only that child. No service discovery.
"""
import json
import os
from pathlib import Path
import random
import subprocess
import sys
import tempfile
import threading
from time import monotonic, sleep

MAC = sys.platform == "darwin"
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


def compare(files):
    for path, expected in files.items():
        if read(path) != expected:
            raise AssertionError(f"wrong or missing file: {path.name}")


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
        self.command = [binary, "fs", "serve", "--apply", "--canonical-namespace",
                        "--mount", self.mount, "--native-root", home / "fold-native",
                        "--enrollment-interval=2s", "--enrollment-stable-for=1s"]
        if MAC:
            group = Path.home() / "Library/Group Containers/group.vip.jstar.codexfold"
            self.resource = group / "release-test"
            self.resource.mkdir(parents=True)
            self.mount.mkdir()
            self.command += ["--frontend=native-fskit", "--fskit-resource", self.resource]

    def start(self):
        self.process = subprocess.Popen(self.command)
        if MAC and not self.mounted:
            wait_for("FSKit socket", (self.resource / "daemon.sock").exists)
            run("mount", "-F", "-t", "codexfoldnative", self.resource, self.mount)
            self.mounted = True

        def healthy():
            if self.process.poll() is not None:
                raise RuntimeError("service exited during startup")
            try:
                return bool((self.mount / ".codexfold-health").read_bytes())
            except OSError:
                return False

        wait_for("mount", healthy)
        self.ready.set()

    def stop(self, crash=False):
        self.ready.clear()
        if self.process is None:
            return
        if self.process.poll() is not None:
            raise RuntimeError("unexpected service exit")
        if crash:
            self.kills += 1
            self.process.kill()
        else:
            self.process.terminate()
        self.process.wait(timeout=60)
        self.process = None

    def counts(self):
        return (len(list(self.store.glob("fs/sessions/*/state.json"))),
                len(list(self.store.glob("fs/snapshots/*/native.jsonl"))),
                len(list(self.store.glob("objects/*/*"))))

    def rest(self):
        # Report the work left and CPU use separately. A stable number of
        # files alone does not prove the service stopped using the processor.
        before = self.counts()
        previous = cpu_seconds(self.process.pid)
        samples = []
        for minute in range(1, 6):
            start = monotonic()
            for _ in range(6):
                sleep(10)
                if self.process.poll() is not None:
                    raise RuntimeError("service exited during idle observation")
            after = self.counts()
            current = cpu_seconds(self.process.pid)
            percent = round(100 * (current - previous) / (monotonic() - start), 1)
            print(f"minute {minute}: folded/originals/loose {before} -> {after}, CPU {percent}%")
            samples.append(percent)
            before, previous = after, current
        return samples, after

    def check_store(self):
        self.stop()
        run(self.binary, "pack", "build", "--store", self.store, timeout=600)
        for command in (("pack", "doctor"), ("doctor",)):
            report = run(self.binary, *command, "--store", self.store, timeout=600)
            print(report)
            if "issues=0" not in report.split():
                raise AssertionError("store verification failed")
        self.start()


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


def change(rng, service, path, old):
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
        elif operation == "delete":
            path.unlink()
        elif path.read_bytes() != old:
            raise AssertionError(f"wrong read: {path.name}")
    except OSError:
        now = recover_read(service, path)
        # A failed write may have written a prefix. Check both sides of it.
        allowed = now == old or now == new
        if now is not None and operation == "append":
            allowed |= now.startswith(old) and new.startswith(now)
        if now is not None and operation == "overwrite" and not allowed:
            allowed = any(now == old[:at] + patch[:n] + old[at+n:] for n in range(len(patch)+1))
        if not allowed:
            raise AssertionError(f"unexpected bytes after interrupted {operation}: {path.name}")
        return now, 1, 0
    if operation == "delete":
        now = recover_read(service, path)
        if now is not None:
            if WINDOWS and now == old and epoch != service.kills:
                # Windows can report success while a kill interrupts deletion.
                return old, 0, 1
            raise AssertionError(f"deleted file returned: {path.name}")
    return new, 0, 0


def exercise(service, files, seconds):
    stopped = threading.Event()
    errors, totals = [], []
    end = monotonic() + seconds

    def writer(index, paths):
        rng = random.Random(50100 + index)
        actions = cut = returned = 0
        try:
            while not stopped.is_set() and monotonic() < end:
                if not service.ready.wait(1):
                    continue
                path = rng.choice(paths)
                files[path], interrupted, revived = change(rng, service, path, files[path])
                actions += 1
                cut += interrupted
                returned += revived
                sleep(rng.random() * 0.2)
            totals.append((actions, cut, returned))
        except Exception as err:
            errors.append(err)
            stopped.set()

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
    if errors:
        raise errors[0]
    operations, cut, returned = map(sum, zip(*totals))
    if not service.kills or operations == cut:
        raise AssertionError("no kill or no completed operation")
    compare(files)
    print(f"{operations} operations, {cut} interrupted, {returned} interrupted deletions, {service.kills} kills")
    return dict(operations=operations, interrupted=cut, returned=returned,
                kills=service.kills, restart=round(longest, 1))


def main():
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("Release tests require a disposable GitHub runner.")
    home = Path(tempfile.mkdtemp(prefix="fold-release-"))
    os.environ["CODEX_HOME"] = str(home)
    (home / "archived_sessions").mkdir()
    rng = random.Random(501)
    pieces = [rng.randbytes(1400) for _ in range(200)]
    files = {}
    for i in range(200):
        path = home / "sessions" / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
        path.write_bytes(files[path])
    binary = Path(sys.argv[1]).resolve(strict=True)
    service = Service(binary, home)
    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("first fold", lambda: service.counts()[0] > 0)
        compare(files)
        result = exercise(service, files, 600)
        result["cpu"], result["counts"] = service.rest()
        compare(files)
        service.check_store()
        compare(files)
        print(run(binary, "fs", "restore-all", "--apply", timeout=600))
        compare(files)
        if MAC:
            run("umount", service.mount)
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        compare(files)
        print("All generated files match after deactivation.")
        Path("measurements.json").write_text(json.dumps(result))
    finally:
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    main()
