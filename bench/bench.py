"""Compares two builds of CodexFold on Linux with made-up sessions."""
import faulthandler, hashlib, json, os, random, re, signal, statistics, subprocess, sys, tempfile, threading, time
from pathlib import Path

UNIT = "com.codexfold.fs.service"
PROGRAM = Path.home() / ".local/bin/codexfold"
UNIT_FILE = Path.home() / ".config/systemd/user" / UNIT
# The default settings, except that a file is ready after a minute, not an hour.
everyday = ["--install-argument=--enrollment-interval=5m0s", "--install-argument=--enrollment-stable-for=1m0s"]
quick = {"--install-argument=--enrollment-interval=2s", "--install-argument=--enrollment-stable-for=1s"}


def run(*args, check=True, **kw):
    return subprocess.run([str(a) for a in args], check=check, text=True, capture_output=True, **kw)


def show(name):
    return run("systemctl", "--user", "show", "-P", name, UNIT).stdout.strip()


def cpu_ms():
    try:
        text = Path("/sys/fs/cgroup" + show("ControlGroup") + "/cpu.stat").read_text()
        return int(text.split("usage_usec")[1].split()[0]) / 1000
    except (OSError, IndexError):
        return None


def memory_mb():
    pid = show("MainPID")
    try:
        line = [l for l in Path(f"/proc/{pid}/status").read_text().splitlines() if l.startswith("VmRSS")][0]
        return int(line.split()[1]) // 1024
    except (OSError, IndexError):
        return 0


def digest(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        while block := f.read(1 << 20):
            h.update(block)
    return h.hexdigest()


class Home:
    def __init__(self, count, seed=1, large=True):
        self.root = Path(tempfile.mkdtemp(prefix="cf-", dir=os.environ.get("BENCH_DIR") or str(Path.home())))
        self.home = self.root / "codex"
        self.store = self.home / "fold-store"
        os.environ["CODEX_HOME"] = str(self.home)
        rng = random.Random(seed)
        shared = [json.dumps({"type": "response_item", "text": rng.randbytes(700).hex()}) for _ in range(200)]
        self.expected = {}
        for n in range(count):
            folder = self.home / f"sessions/2026/{1 + n % 12:02}/{1 + n % 28:02}"
            folder.mkdir(parents=True, exist_ok=True)
            size = 1_500_000 if large and n % 50 == 49 else 12_000
            lines, total = [], 0
            while total < size:
                line = rng.choice(shared) if rng.random() < 0.6 else json.dumps({"n": n, "text": rng.randbytes(700).hex()})
                lines.append(line)
                total += len(line) + 1
            data = ("\n".join(lines) + "\n").encode()
            path = folder / f"rollout-{n:05}.jsonl"
            path.write_bytes(data)
            os.utime(path, (time.time() - 7200,) * 2)
            self.expected[path] = hashlib.sha256(data).hexdigest()
        (self.home / "archived_sessions").mkdir(exist_ok=True)

    def setup(self, binary, arguments=quick):
        begin = time.time()
        try:
            done = run(binary, "setup", "start", "--apply", *arguments, check=False, timeout=120)
            problem = done.returncode and f"{done.stdout}{done.stderr}"
        except subprocess.TimeoutExpired as error:
            problem = f"still going after {error.timeout} s"
        if problem:
            print("setup failed:", problem)
            print(run("systemctl", "--user", "status", UNIT, "--no-pager", "-l", check=False).stdout)
            print(run("journalctl", "--user", "-u", UNIT, "--no-pager", "-n", "20", check=False).stdout)
            for log in sorted((self.store / "service/logs").glob("*.log")):
                print(f"--- {log.name}\n" + "\n".join(log.read_text(errors="replace").splitlines()[-30:]))
            print(run("sudo", "dmesg", check=False).stdout[-1500:], flush=True)
            sys.exit(1)
        print(f"set up in {time.time() - begin:.1f} s, version {binary.parent.name}", flush=True)

    def folded(self):
        try:
            return sum(1 for d in os.scandir(self.store / "fs/sessions") if d.is_dir() and os.path.exists(d.path + "/state.json"))
        except FileNotFoundError:
            return 0

    def originals(self):
        try:
            return sum(1 for d in os.scandir(self.store / "fs/snapshots") if os.path.exists(d.path + "/native.jsonl"))
        except FileNotFoundError:
            return 0

    def loose(self):
        try:
            return sum(len(os.listdir(d.path)) for d in os.scandir(self.store / "objects") if d.is_dir())
        except FileNotFoundError:
            return 0

    def compare(self, paths=None):
        wrong = [str(p) for p in (paths or self.expected) if digest(p) != self.expected[p]]
        print(f"compared {len(paths or self.expected)} files, different: {len(wrong)} {wrong[:3]}", flush=True)
        if wrong:
            sys.exit(1)

    def until_settled(self, limit):
        start, quiet = time.time(), 0
        while time.time() - start < limit:
            done = self.folded() >= len(self.expected) and self.originals() == 0
            quiet = quiet + 1 if done else 0
            if quiet >= 5:
                return True
            time.sleep(2)
        return False

    def remove(self):
        run("systemctl", "--user", "disable", "--now", UNIT, check=False)
        run("fusermount3", "-uz", self.home / "fold-fs", check=False)
        for path in (PROGRAM, UNIT_FILE):
            path.unlink(missing_ok=True)
        run("systemctl", "--user", "daemon-reload", check=False)
        run("chmod", "-R", "u+w", self.root, check=False)
        run("rm", "-rf", self.root, check=False)


def replace_program(binary):
    temporary = PROGRAM.with_name("codexfold.new")
    run("cp", binary, temporary)
    os.chmod(temporary, 0o755)
    os.replace(temporary, PROGRAM)


def busy(samples):
    """Share of one core in each interval of (time, cpu) samples."""
    return [100 * (b[1] - a[1]) / 1000 / (b[0] - a[0]) for a, b in zip(samples, samples[1:]) if b[1] is not None and a[1] is not None and b[0] > a[0] and b[1] >= a[1]]


def text(shares):
    return f"median {statistics.median(shares):.1f} % average {statistics.mean(shares):.1f} %" if shares else "no samples"


def fold(label, binary, count, limit, arguments=quick):
    home = Home(count)
    start = time.time()
    home.setup(binary, arguments)
    folding, cleaning, reached, first, last = [], [], {}, None, 0
    while time.time() - start < limit:
        now, folded, originals = time.time() - start, home.folded(), home.originals()
        for part in range(1, 11):
            if folded >= count * part / 10:
                reached.setdefault(part * 10, now)
        (folding if folded < count else cleaning).append((now, cpu_ms()))
        if int(now) % 60 < 2: print(f"  {now:5.0f} s  folded {folded:5}  originals {originals:5}  processor {(cpu_ms() or 0) / 1000:7.1f} s", flush=True)
        if folded >= count and originals == 0:
            last += 1
            if last == 1:
                first = now
            if last >= 5 and home.loose() == 0 or last > 60:
                break
        time.sleep(2)
    print(f"RESULT fold {label}: files folded after " + " ".join(f"{p}%={s:.0f}s" for p, s in reached.items()))
    print(f"RESULT fold {label}: originals gone after {first and round(first)} s, left {home.originals()}, loose objects {home.loose()}, memory {memory_mb()} MB")
    print(f"RESULT fold {label}: core while folding {text(busy(folding))}; while cleaning {text(busy(cleaning))}", flush=True)
    lines = [l for log in sorted((home.store / "service/logs").glob("*.log")) for l in log.read_text(errors="replace").splitlines()]
    said = [l for l in lines if "reload deferred" in l]
    kinds = {}
    for l in said:
        kinds[l.split("mounted: ")[-1][-120:]] = kinds.get(l.split("mounted: ")[-1][-120:], 0) + 1
    print(f"RESULT fold {label}: reload deferred {len(said)} times, recovered {sum('reload recovered' in l for l in lines)} times, {kinds}; last {[l for l in lines if 'managed session reload' in l][-1:]}", flush=True)
    home.compare()
    home.remove()


def start(versions, count):
    home = Home(count, large=False)
    home.setup(versions[-1][1])
    if not home.until_settled(5400):
        print(f"not settled: folded {home.folded()} originals {home.originals()}")
    print(f"store ready: {home.folded()} folded", flush=True)
    files, rng = list(home.expected), random.Random(5)
    times = {label: {"cold": [], "warm": []} for label, _ in versions}
    for round_ in range(8):
        kind = "cold" if round_ % 2 == 0 else "warm"
        for label, binary in versions if round_ % 4 < 2 else versions[::-1]:
            run("systemctl", "--user", "stop", UNIT)
            replace_program(binary)
            if kind == "cold":
                subprocess.run(["sudo", "sh", "-c", "sync; echo 3 > /proc/sys/vm/drop_caches"], check=True)
            begin = time.time()
            starting = subprocess.Popen(["systemctl", "--user", "start", UNIT])
            path = rng.choice(files)
            while True:
                try:
                    with open(path, "rb") as f:
                        f.read(1)
                    break
                except OSError:
                    if time.time() - begin > 180:
                        sys.exit(f"{label}: no file after 180 s")
                    time.sleep(0.02)
            readable = time.time() - begin
            starting.wait()
            ready = time.time() - begin
            home.compare(rng.sample(files, 60))
            time.sleep(12)
            times[label][kind].append(readable)
            print(f"start {kind} {label}: first file {readable:.2f} s, service ready {ready:.2f} s, core after 12 s {cpu_ms() / 1000:.1f} s, memory {memory_mb()} MB", flush=True)
    for label, kinds in times.items():
        for kind, values in kinds.items():
            print(f"RESULT start {label} {kind}: first of {count} files after median {statistics.median(values):.2f} s ({' '.join(f'{v:.2f}' for v in values)})")
    home.compare()
    home.remove()


def idle(label, binary, folder, count, minutes):
    home = Home(count, large=False)
    home.setup(folder)
    if not home.until_settled(5400):
        print(f"not settled: folded {home.folded()} originals {home.originals()}")
    run("systemctl", "--user", "stop", UNIT)
    unit = UNIT_FILE.read_text()
    for text_, default in (("2s", "5m0s"), ("1s", "1h0m0s")):
        unit = unit.replace(f"--enrollment-interval={text_}", f"--enrollment-interval={default}").replace(f"--enrollment-stable-for={text_}", f"--enrollment-stable-for={default}")
        unit = unit.replace(f'"--enrollment-interval" "{text_}"', f'"--enrollment-interval" "{default}"').replace(f'"--enrollment-stable-for" "{text_}"', f'"--enrollment-stable-for" "{default}"')
    UNIT_FILE.write_text(unit)
    print([l for l in unit.splitlines() if l.startswith("ExecStart")], flush=True)
    replace_program(binary)
    run("systemctl", "--user", "daemon-reload")
    run("systemctl", "--user", "start", UNIT)
    begin, samples = time.time(), []
    while time.time() - begin < minutes * 60:
        samples.append((time.time() - begin, cpu_ms()))
        time.sleep(5)
    for name, a, b in (("first 20 minutes", 60, 1200), ("20 minutes to the end", 1200, 1e9)):
        print(f"RESULT idle {label}: {count} files, {name}: {text(busy([s for s in samples if a <= s[0] < b]))}")
    print(f"RESULT idle {label}: memory {memory_mb()} MB", flush=True)
    home.compare()
    home.remove()


class Crash:
    """Writes to folded files while the service is killed again and again."""

    def __init__(self, label, binary, seed, minutes):
        self.home = Home(150, seed)
        self.home.setup(binary)
        self.label, self.binary, self.seed = label, binary, seed
        self.end = time.time() + minutes * 60
        self.content = {p: p.read_bytes() for p in self.home.expected}
        self.operations = self.cut = self.kills = 0
        self.problems = []
        self.lock = threading.Lock()
        self.start, self.killed, self.history = time.time(), [], {p: [] for p in self.content}

    def wait_read(self, path):
        """What the file holds once the service is there again, None if it is gone."""
        until, missing = time.time() + 120, 0
        while time.time() < until:
            try:
                return path.read_bytes()
            except FileNotFoundError:
                try:
                    missing = missing + 1 if (self.home.home / "sessions/2026").is_dir() else 0
                except OSError:
                    missing = 0
                if missing >= 10:
                    return None
            except OSError:
                missing = 0
            time.sleep(0.2)
        raise RuntimeError(f"cannot read {path} for 120 s")

    def problem(self, path, text):
        """Notes what went wrong, and at once what is known about the file."""
        with self.lock:
            self.problems.append(text)
            print("PROBLEM", text)
            for when, what in self.history[path][-25:]:
                print(f"  {when - self.start:8.2f} {what}")
            name = "/" + str(path.relative_to(self.home.home))
            native = self.home.home / "fold-native" / name[1:]
            print("  now", round(time.time() - self.start, 2), "kills at", [round(k - self.start, 2) for k in self.killed][-6:])
            print("  ordinary file:", native.stat() if native.exists() else None)
            try:
                namespace = json.loads((self.home.store / "fs/namespace.json").read_text())
                print("  marked:", {k: v.get(name) for k, v in namespace.items() if isinstance(v, dict) and name in v})
                print("  names:", {k: v for k, v in namespace.get("names", {}).items() if name in v.values()}, "move:", namespace.get("move"), "unresolved:", namespace.get("unresolved"))
            except (OSError, ValueError) as error:
                print("  no namespace:", error)
            for f in (self.home.store / "fs/deletions").glob("*.json"):
                d = json.loads(f.read_text())
                if d["route"] == name:
                    print("  deletion:", d["session_id"], d["deleted_at"])
            sys.stdout.flush()

    def step(self, rng, mine):
        path = rng.choice(mine)
        old = self.content[path]
        kind = rng.choice(["append"] * 6 + ["overwrite", "truncate", "replace", "remove", "read", "read"])
        allowed = []
        if old is None:
            kind = "create"
        if kind == "append":
            added = rng.randbytes(rng.choice([80, 3000, 40_000, 300_000]))
            new = old + added
        elif kind == "overwrite" and len(old) > 10:
            at = rng.randrange(len(old))
            patch = rng.randbytes(rng.choice([1, 500, 20_000]))
            new = old[:at] + patch + old[at + len(patch):]
        elif kind == "truncate":
            new = old[:rng.randrange(len(old) + 1)]
        elif kind in ("replace", "create"):
            new = rng.choice([v for v in self.content.values() if v is not None][:20]) + rng.randbytes(5000)
        elif kind == "remove":
            new = None
        else:
            kind, new = "read", old
        self.history[path].append((time.time(), f"{kind} {old and len(old)} -> {new and len(new)}"))
        try:
            if kind == "append":
                with open(path, "ab", buffering=0) as f:
                    view = memoryview(added)
                    while view:
                        view = view[f.write(view):]
                    if rng.random() < 0.3:
                        os.fsync(f.fileno())
            elif kind == "overwrite":
                with open(path, "r+b", buffering=0) as f:
                    done = 0
                    while done < len(patch):
                        done += os.pwrite(f.fileno(), patch[done:], at + done)
            elif kind == "truncate":
                os.truncate(path, len(new))
            elif kind in ("replace", "create"):
                temporary = path.with_name(path.name + ".tmp")
                temporary.write_bytes(new)
                os.replace(temporary, path)
            elif kind == "remove":
                path.unlink()
            elif path.read_bytes() != old:
                self.problem(path, f"read {path.name}: wrong bytes")
            self.content[path] = new
        except OSError as error:
            self.history[path].append((time.time(), f"cut off: {error!r}"))
            with self.lock:
                self.cut += 1
            now = self.wait_read(path)
            fine = now == old or now == new
            if not fine and now is not None and old is not None and kind == "append":
                fine = now.startswith(old) and new.startswith(now)
            if not fine and now is not None and kind == "overwrite":
                same = 0
                while same < len(now) and same < len(new) and now[same] == new[same]:
                    same += 1
                fine = now[same:] == old[same:] or now[same:] == old[same:len(now)]
            if not fine:
                self.problem(path, f"{kind} of {path.name} cut off: {now and len(now)} bytes, before {old and len(old)}, meant {new and len(new)}")
            self.content[path] = now
        with self.lock:
            self.operations += 1

    def work(self, index):
        rng = random.Random(self.seed * 100 + index)
        mine = [p for n, p in enumerate(self.content) if n % 4 == index]
        try:
            while time.time() < self.end and not self.problems:
                self.step(rng, mine)
                time.sleep(rng.random() * 0.15)
        except Exception as error:  # noqa: BLE001
            self.problems.append(f"writer {index}: {error!r}")

    def keep(self):
        run("systemctl", "--user", "stop", UNIT, check=False)
        run("fusermount3", "-uz", self.home.home / "fold-fs", check=False)
        fs = self.home.store / "fs"
        stuck = {p.stem for p in (fs / "deletions").glob("*.json")} | {p.parent.name.rsplit("-", 1)[0] if p.parent.parent.name == "retired" else p.parent.name for p in fs.glob("*/*/retire.request.json")}
        print("stuck:", *stuck)
        paths = [self.home.store / "service/logs", *(p for name in stuck for p in (fs / "deletions" / f"{name}.json", fs / "sessions" / name, fs / "deleted" / name, fs / "snapshots" / name, self.home.store / "manifests" / f"{name}.json", *fs.glob(f"retired/{name}-*")))]
        run("tar", "--zstd", "-cf", "stuck.tar.zst", *(p for p in paths if p.exists()), check=False)

    def explain(self):
        seen = {}
        for log in sorted((self.home.store / "service/logs").glob("*.log")):
            for line in log.read_text(errors="replace").splitlines():
                line = line.split("Z ", 1)[-1]
                line = re.sub(r"temporarily unavailable for .*", "temporarily unavailable", line)
                key = re.sub(r"file-[0-9a-f]+|[0-9]+", "#", line)
                seen.setdefault(key, [0, line])[0] += 1
        for count, line in sorted(seen.values(), reverse=True)[:40]:
            print(f"{count:5} x {line[:400]}")
        fs = self.home.store / "fs"
        for folder in ("sessions", "deleted", "deletions"):
            if (fs / folder).is_dir():
                for path in sorted((fs / folder).rglob("*"))[:400]:
                    if path.is_file() and not path.name.startswith(".codexfold-initial"):
                        print(folder, path.relative_to(fs / folder), path.stat().st_size)
        sys.stdout.flush()

    def watch(self):
        """Ends the run when a stage takes too long, and says where all wait."""
        while True:
            time.sleep(5)
            what, until = self.stage
            if time.time() > until:
                break
        out = lambda *words: print(*words, flush=True)
        out(f"RESULT crash {self.label} seed {self.seed}: {what} hangs, kills at", [round(k - self.start) for k in self.killed][-4:], "now", round(time.time() - self.start))
        faulthandler.dump_traceback(sys.stdout.fileno(), all_threads=True)
        shell = lambda text, limit=40: subprocess.run(["timeout", str(limit), "bash", "-c", text], stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, errors="replace").stdout
        out(shell("systemctl --user --no-pager status " + UNIT + " | tail -n 25; ps -eo pid,ppid,stat,etimes,wchan:32,args | grep -i 'codexfold\\|python3' | grep -v grep | cut -c1-260"))
        out(shell("for c in /sys/fs/fuse/connections/*; do echo $c waiting $(sudo cat $c/waiting); done; mount | grep -i fuse"))
        out(shell("for p in $(pgrep codexfold) $(pgrep python3); do for t in /proc/$p/task/*; do echo \"== $(cat $t/comm) $t $(sudo cat $t/wchan)\"; sudo head -n 8 $t/stack; done; done")[-30000:])
        pid = shell("systemctl --user show -P MainPID " + UNIT).strip()
        out("service", pid, shell(f"kill -QUIT {pid}; sleep 4") if pid not in ("", "0") else "")
        for log in sorted((self.home.store / "service/logs").glob("*.log")):
            text = log.read_text(errors="replace")
            out(log.name, "...", text[-3000:] if "SIGQUIT" not in text else text[text.rindex("SIGQUIT"):][:120000])
        os._exit(1)

    def run(self):
        self.stage = "a writer", self.end + 200
        threading.Thread(target=self.watch, daemon=True).start()
        rng = random.Random(self.seed)
        writers = [threading.Thread(target=self.work, args=(n,)) for n in range(4)]
        for w in writers:
            w.start()
        while any(w.is_alive() for w in writers):
            time.sleep(4 + rng.random() * 14)
            pid = int(show("MainPID") or 0)
            if pid and time.time() < self.end and show("ActiveState") == "active":
                os.kill(pid, signal.SIGKILL)
                self.kills += 1
                self.killed.append(time.time())
        self.stage = "the last comparison", time.time() + 200
        for path, data in self.content.items():
            now = self.wait_read(path)
            if now != data:
                self.problem(path, f"end: {path.name} has {now and len(now)} bytes, expected {data and len(data)}")
        print(f"RESULT crash {self.label} seed {self.seed}: {self.operations} operations, {self.kills} kills, {self.cut} cut off, folded now {self.home.folded()}, problems {len(self.problems)} {self.problems[:5]}", flush=True)
        off = False
        for attempt in range(3):
            self.stage = "restore-all", time.time() + 300
            done = run(self.binary, "fs", "restore-all", "--apply", check=False)
            print(f"restore-all try {attempt + 1}: {done.returncode}", (done.stdout + done.stderr)[-500:], flush=True)
            if off := done.returncode == 0:
                break
            time.sleep(20)
        if not off:
            self.explain()
            self.keep()
            sys.exit(f"RESULT crash {self.label} seed {self.seed}: cannot be turned off")
        self.stage = "turning off", time.time() + 300
        for command in (["fs", "service", "stop", "--apply"], ["fs", "namespace", "deactivate", "--apply"]):
            done = run(self.binary, *command, check=False, timeout=600)
            print(" ".join(command), done.returncode, (done.stdout + done.stderr)[-300:], flush=True)
        wrong = [p.name for p, data in self.content.items() if (p.read_bytes() if p.exists() else None) != data]
        print(f"RESULT crash {self.label} seed {self.seed}: turned off, different files: {len(wrong)} {wrong[:5]}", flush=True)
        if self.problems or wrong:
            self.explain()
            self.keep()
            sys.exit(1)
        self.home.remove()


class Own(Crash):
    """Finds where the service asks its own mount, which it must never do."""

    def run(self):
        self.stage = "a writer", self.end + 300
        threading.Thread(target=self.watch, daemon=True).start()
        program = 'kprobe:request_wait_answer /strncmp(comm, "codexfold", 9) == 0/ { @asked[pid, ustack(perf, 24)] = count(); } interval:s:1 { printf("."); }'
        trace = subprocess.Popen(["sudo", "bpftrace", "-e", program], stdout=open("trace.txt", "w"), stderr=subprocess.STDOUT)
        time.sleep(15)
        writers = [threading.Thread(target=self.work, args=(n,)) for n in range(4)]
        for w in writers:
            w.start()
        services, begin, restarted = set(), time.time(), False
        while any(w.is_alive() for w in writers):
            services.add(show("MainPID"))
            time.sleep(1)
            if not restarted and time.time() > (begin + self.end) / 2:
                restarted = True
                print(run("systemctl", "--user", "restart", UNIT, check=False), flush=True)
        print("services", services, "operations", self.operations, "problems", self.problems[:3], "folded", self.home.folded(), flush=True)
        done = run(self.binary, "fs", "restore-all", "--apply", check=False)
        print("restore-all", done.returncode, (done.stdout + done.stderr)[-300:], flush=True)
        services.add(show("MainPID"))
        run("sudo", "pkill", "-INT", "bpftrace", check=False)
        trace.wait(timeout=60)
        found = Path("trace.txt").read_text()
        print(found[:600])
        entries = re.findall(r"@asked\[(\d+), ?(.*?)\]: (\d+)", found, re.S)
        addresses = sorted({line.split()[0] for _, stack, _ in entries for line in stack.strip().splitlines() if line.strip()})
        resolved = subprocess.run(["go", "tool", "addr2line", str(self.binary)], input="\n".join("0x" + a for a in addresses) + "\n", text=True, capture_output=True).stdout.splitlines()
        names = dict(zip(addresses, zip(resolved[::2], resolved[1::2])))
        total = {}
        for pid, stack, count in entries:
            frames = [names.get(line.split()[0], ("?", "?")) for line in stack.strip().splitlines() if line.strip()]
            frames = [f"{name.replace('github.com/jstar0/codexfold/internal/', '')} {place.rsplit('/', 1)[-1]}" for name, place in frames if not name.startswith(("syscall.", "internal/", "runtime."))]
            key = (pid in services, "\n    ".join(frames[:14]))
            total[key] = total.get(key, 0) + int(count)
        own = sum(n for (mine, _), n in total.items() if mine)
        print(f"RESULT own {self.label}: the service asked its own mount {own} times, its children {sum(total.values()) - own} times")
        for (mine, stack), count in sorted(total.items(), key=lambda e: (-e[0][0], -e[1])):
            print("SERVICE" if mine else "child", count, "\n   ", stack, flush=True)
        os._exit(own != 0)


def main():
    what, a, b = sys.argv[1], Path(sys.argv[2]).resolve(), Path(sys.argv[3]).resolve()
    versions = [("before", a), ("after", b)]
    if what == "fold":
        for label, binary in versions:
            fold(label, binary, int(sys.argv[4]), 1500)
    elif what == "pace":
        label, binary = versions[sys.argv[5] == "after"]
        fold(label, binary, int(sys.argv[4]), int(sys.argv[6]) * 60, everyday)
    elif what == "start":
        start(versions, int(sys.argv[4]))
    elif what == "idle":
        label, binary = versions[sys.argv[5] == "after"]
        idle(label, binary, b, int(sys.argv[4]), int(sys.argv[6]))
    elif what == "own":
        label, binary = versions[sys.argv[5] == "after"]
        Own(label, binary, int(sys.argv[4]), int(sys.argv[6])).run()
    elif what == "crash":
        label, binary = versions[sys.argv[5] == "after"]
        Crash(label, binary, int(sys.argv[4]), int(sys.argv[6])).run()


main()
