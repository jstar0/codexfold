"""The kill test of bench.py on a Mac: no service manager, `fs serve` is started
again by a thread, and the mount stays while the service is away."""
import sys
from pathlib import Path
source = (Path(__file__).parent / "bench.py").read_text()
exec(compile(source.rsplit("\nmain()", 1)[0], "bench.py", "exec"))
import shutil, signal, traceback

def generations(label, store):
    """How many pack generations are left, how much they take up, and what the log says about packing."""
    seen, folders = {}, [d for d in (store / "packs").iterdir() if d.name.startswith("gen-")]
    for d in folders:
        for p in d.rglob("*"):
            try: s = p.stat()
            except FileNotFoundError: continue
            if p.is_file(): seen[s.st_ino] = s.st_size
    logs = [p for p in [*(store / "service/logs").glob("*.log"), Path("serve.log")] if p.exists()]
    text = "\n".join(p.read_text(errors="replace") for p in logs)
    waiting = [p.stem for p in (store / "fs/deletions").glob("*.json") if (store / "fs/sessions" / p.stem).is_dir()]
    print(f"RESULT generations {label}: {len(folders)} left, {sum(seen.values()) / 1e6:.1f} MB; deleted sessions still waiting {len(waiting)}; failed removals {text.count('collect old storage generations')}, failed checksums {text.count('CRC check failed')}, log {len(text)} bytes", flush=True)

class Mac(Crash):
    def __init__(self, binary, seed, minutes, resource):
        global UNIT
        UNIT = "none"
        self.binary, self.resource, self.service, self.up = binary, resource, None, True
        self.busy, self.started = {}, time.time()
        Home.setup = lambda home, _: self.begin(home)
        super().__init__("after", binary, seed, minutes)

    def begin(self, home):
        h = home.home
        self.log = open("serve.log", "ab", buffering=0)
        self.arguments = [self.binary, "fs", "serve", "--apply", "--canonical-namespace", "--frontend", "native-fskit", "--codex-home", h, "--store", home.store,
                          "--mount", h / "fold-fs", "--native-root", h / "fold-native", "--fskit-resource", self.resource,
                          "--enrollment-interval", "2s", "--enrollment-stable-for", "1s", "--enrollment-batch-size", "64", *(["--operation-trace", Path("trace.log").resolve()] if MODE in ("trace", "aimed") else [])]
        (h / "fold-fs").mkdir(); (h / "fold-native").mkdir(); Path(self.resource).mkdir(parents=True, exist_ok=True)
        threading.Thread(target=self.serve, daemon=True).start()
        for _ in range(60):
            if (Path(self.resource) / "daemon.sock").exists(): break
            time.sleep(0.5)
        print(subprocess.run(["mount", "-F", "-t", "codexfoldnative", self.resource, h / "fold-fs"], capture_output=True, text=True, timeout=60))
        done = run(self.binary, "fs", "namespace", "activate", "--codex-home", h, "--mount", h / "fold-fs", "--native-root", h / "fold-native", "--apply", check=False)
        print("activate", done.returncode, (done.stdout + done.stderr)[-600:], flush=True)
        print(sorted(os.listdir(h)), os.path.realpath(h / "sessions"))
        if done.returncode: sys.exit(1)
        if MODE == "look": control(h); watch_calls(self.service.pid)
        if MODE == "profile": threading.Thread(target=self.profile, args=(home,), daemon=True).start()
        if MODE != "cost": time.sleep(20)
        print("folded", home.folded(), flush=True)

    def profile(self, home):
        """profile: what the service spends its processor time on, 30 s in the middle of the round."""
        time.sleep(80); logs = home.store / "service/logs"; logs.mkdir(parents=True, exist_ok=True)
        self.service.send_signal(signal.SIGUSR2); time.sleep(36)
        for file in logs.glob("cpu-*.pprof"):
            for more in (["-top"], ["-top", "-cum"], ["-tree", "-focus=codexfold/internal", "-nodecount=70"]):
                text = subprocess.run(["go", "tool", "pprof", *more, "-nodecount=75", str(self.binary), str(file)] if "-tree" not in more else ["go", "tool", "pprof", *more, str(self.binary), str(file)], capture_output=True, text=True).stdout
                print("--- profile", *more); print(text[:16000], flush=True)

    def serve(self):
        while self.up:
            self.service = subprocess.Popen([str(a) for a in self.arguments], stdout=self.log, stderr=self.log)
            self.started = time.time()
            self.service.wait()
            time.sleep(12 if MODE == "aimed" and self.up else 0.3)

    def step(self, rng, mine):
        self.busy[threading.get_ident()] = time.time()
        try: super().step(rng, mine)
        finally: self.busy.pop(threading.get_ident(), None)

    def stuck(self):
        """One operation takes 25 s although the service has been there for 8 s: everybody says where they wait."""
        shown = 0
        while shown < 2:
            time.sleep(1)
            began, now = self.started, time.time()
            if now - began < 8 or self.service.poll() is not None or not any(now - t > 25 for t in list(self.busy.values())): continue
            shown += 1
            where = [(round(now - t, 1), "".join(traceback.format_stack(sys._current_frames()[k])[-1:]).strip()) for k, t in list(self.busy.items()) if k in sys._current_frames()]
            print(f"STUCK at {now - self.start:.1f}, service up since {began - self.start:.1f}, descriptor {(Path(self.resource) / 'descriptor.bin').stat().st_mtime - began:.2f} s after its start", where, flush=True)
            logs = self.home.store / "service/logs"; logs.mkdir(parents=True, exist_ok=True)
            before = {p: p.stat().st_mtime for p in logs.iterdir()}
            self.service.send_signal(signal.SIGUSR1)
            extension = subprocess.run(["pgrep", "-x", "CodexFoldFSKitModule"], capture_output=True, text=True).stdout.split()
            for pid in extension[:1]:
                subprocess.run(["sudo", "sample", pid, "1", "-mayDie", "-file", "sample.txt"], capture_output=True, timeout=60)
            if Path("sample.txt").exists():
                print("--- extension"); print("\n".join(l[:200] for l in Path("sample.txt").read_text(errors="replace").splitlines() if "Module) +" in l or "(in CodexFoldFSKitModule)" in l or "Thread_" in l)[:9000], flush=True)
            for p in sorted(logs.iterdir()):
                if p.stat().st_mtime != before.get(p):
                    data = p.read_bytes()
                    if not p.name.startswith("goroutine"): continue
                    print("--- service", p.name)
                    text = data.decode(errors="replace")
                    blocks = [b for b in text.split("\n\n") if any(w in b for w in ("syscall", "Mutex", "sync.", "semacquire", "mountfs."))]
                    print("\n\n".join("\n".join(b.split("\n")[:24]) for b in blocks)[:16000], flush=True)
            spin = subprocess.run(["sudo", "spindump", "-notarget", "1", "20", "-stdout"], capture_output=True, text=True, errors="replace", timeout=120).stdout
            print("--- kernel")
            for part in spin.split("\nProcess: ")[1:]:
                if part.split()[0] in ("codexfold", "python3", "Python", "python3.15", "lsof", "CodexFoldFSKitModule", "fskitd", "fskit_agent"):
                    print("Process:", "\n".join(l[:170] for l in part.splitlines()[:1] + [l for l in part.splitlines() if "Thread 0x" in l or "lifs" in l or "vn_" in l or "nameiat" in l or "kernel" in l and "VNOP" in l or "lck_" in l or "blocked" in l])[:5000], flush=True)

    def run(self):
        self.stage = "a writer", self.end + 200
        threading.Thread(target=self.watch, daemon=True).start()
        threading.Thread(target=self.stuck, daemon=True).start()
        rng = random.Random(self.seed)
        writers = [threading.Thread(target=self.work, args=(n,)) for n in range(4)]
        for w in writers: w.start()
        while any(w.is_alive() for w in writers):
            if MODE == "aimed":
                time.sleep(3)
                asked.clear(); aim["kind"] = rng.choice(["truncate", "truncate", "replace", "unlink", "append", "append", "pwrite"])
                asked.wait(20); time.sleep(rng.random() * 0.004)
            else:
                time.sleep(4 + rng.random() * 14)
            if time.time() < self.end and KILL:
                self.service.kill(); self.kills += 1; self.killed.append(time.time())
        self.stage = "the last comparison", time.time() + 200
        used = subprocess.run(["ps", "-o", "time=,etime=", "-p", str(self.service.pid)], capture_output=True, text=True).stdout.split()
        print(f"RESULT service: processor time and age since its last start {used}", flush=True)
        # Nobody writes any more: how soon does the service come to rest?
        self.stage = "coming to rest", time.time() + 600
        logs = self.home.store / "service/logs"; logs.mkdir(parents=True, exist_ok=True)
        spent = lambda: sum(float(x) * 60 ** n for n, x in enumerate(reversed(subprocess.run(["ps", "-o", "time=", "-p", str(self.service.pid)], capture_output=True, text=True).stdout.strip().split(":"))))
        generations("when the writing ends", self.home.store)
        still = lambda: sum((self.home.store / "fs/sessions" / p.stem).is_dir() for p in (self.home.store / "fs/deletions").glob("*.json"))
        def clearing():
            began, first = time.time(), still()
            while still() and time.time() - began < 550: time.sleep(0.5)
            print(f"RESULT clearing: {first} deleted sessions waited when the writing ended, all cleared {time.time() - began:.1f} s later, {still()} left", flush=True)
        threading.Thread(target=clearing, daemon=True).start()
        before, shares = spent(), []
        for n in range(36):
            if n == 30: self.service.send_signal(signal.SIGUSR2)
            time.sleep(10)
            now = spent(); shares.append(f"{(now - before) * 10:.0f}%"); before = now
        for file in logs.glob("cpu-*.pprof"):
            for more in (["-top"], ["-top", "-cum"]):
                print("--- profile", *more); print(subprocess.run(["go", "tool", "pprof", *more, "-nodecount=60", str(self.binary), str(file)], capture_output=True, text=True).stdout[:9000], flush=True)
        generations("after the rest", self.home.store)
        waiting = len(list((self.home.store / "fs/deletions").glob("*.json"))) if hasattr(self, "home") and hasattr(self.home, "store") else "?"
        print(f"RESULT coming to rest, share of one core in each 10 s: {' '.join(shares)}; deletions noted {waiting}, folded {self.home.folded() if hasattr(self, 'home') and hasattr(self.home, 'folded') else '?'}", flush=True)
        self.stage = "the last comparison", time.time() + 200
        for path, data in self.content.items():
            now = self.wait_read(path)
            if now != data:
                self.problem(path, f"end: {path.name} has {now and len(now)} bytes, expected {data and len(data)}")
        print(f"RESULT crash mac seed {self.seed}: {self.operations} operations, {self.kills} kills, {self.cut} cut off, folded now {self.home.folded()}, problems {len(self.problems)} {self.problems[:5]}", flush=True)
        for attempt in range(3):
            self.stage = "restore-all", time.time() + 300
            done = run(self.binary, "fs", "restore-all", "--apply", "--codex-home", self.home.home, check=False)
            print(f"restore-all try {attempt + 1}: {done.returncode}", (done.stdout + done.stderr)[-500:], flush=True)
            if done.returncode == 0: break
            time.sleep(10)
        self.stage = "turning off", time.time() + 300
        done = run("umount", self.home.home / "fold-fs", check=False)
        print("unmount", done.returncode, done.stderr)
        self.up = False; self.service.terminate(); self.service.wait(60)
        done = run(self.binary, "fs", "namespace", "deactivate", "--apply", "--codex-home", self.home.home, check=False)
        print("deactivate", done.returncode, (done.stdout + done.stderr)[-400:], flush=True)
        wrong = [p.name for p, data in self.content.items() if (p.read_bytes() if p.exists() else None) != data]
        print(f"RESULT crash mac seed {self.seed}: turned off, different files: {len(wrong)} {wrong[:5]}", flush=True)
        for p in [p for p in self.content if p.name in wrong or any(p.name in text for text in self.problems)][:3]:
            now, meant = p.read_bytes() if p.exists() else None, self.content[p]
            at = next((i for i, (a, b) in enumerate(zip(now or b"", meant or b"")) if a != b), None)
            print(f"--- {p.name}: on disk {now and len(now)}, expected {meant and len(meant)}, first difference at {at}; the test began at {time.strftime('%H:%M:%S', time.gmtime(self.start))}, kills {[round(k - self.start, 2) for k in self.killed]}")
            for when, what in self.history[p][-25:]: print(f"  {time.strftime('%H:%M:%S', time.gmtime(when))} {when - self.start:8.2f} {what}")
            if Path("trace.log").exists():
                lines = [l for l in Path("trace.log").read_text(errors="replace").splitlines() if p.name in l]
                print("\n".join(l[:230] for l in lines[-60:]))
            for when, what in [h for h in self.history[p] if h[1].split()[0] in ("remove", "replace", "truncate", "create")][-3:]:
                stamp = lambda t: time.strftime("%Y-%m-%d %H:%M:%S", time.localtime(t))
                seen = subprocess.run(["/usr/bin/log", "show", "--info", "--style", "compact", "--start", stamp(when - 1), "--end", stamp(when + 75), "--predicate",
                                       'subsystem == "vip.jstar.codexfold.fskitprofileprobe.module"'], capture_output=True, text=True).stdout.splitlines()
                print(f"  extension after {what}:"); print("\n".join("    " + l[:260] for l in seen if p.name in l or "NOTE" in l)[:9000])
        if self.problems or wrong:
            print(Path("serve.log").read_text(errors="replace")[-6000:])
            os._exit(1)

    def watch(self):
        while True:
            time.sleep(5)
            what, until = self.stage
            if time.time() > until: break
        print("RESULT", what, "hangs, kills at", [round(k - self.start) for k in self.killed][-4:], "now", round(time.time() - self.start), flush=True)
        faulthandler.dump_traceback(sys.stdout.fileno(), all_threads=True)
        print(Path("serve.log").read_text(errors="replace")[-4000:], flush=True)
        os._exit(1)

MODE = sys.argv[5]
KILL = MODE in ("kill", "aimed")

def record(pid, name):
    """Keeps the file calls of one process that lead into the mount, a few others, and the number of all. There are millions."""
    program = ('{n++} n>2000 && n<2012 {print > "NAME.others"; fflush("NAME.others")} '
               r'/\/fold-fs|\/codex\/(archived_)?sessions\// {print; fflush()} END {print n > "NAME.count"}').replace("NAME", name)
    with open(name + ".inside", "wb") as out:
        tool = subprocess.Popen(["sudo", "fs_usage", "-w", "-f", "filesys", str(pid)], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        subprocess.Popen(["awk", program], stdin=tool.stdout, stdout=out)
        tool.stdout.close()

def recorded(name):
    read = lambda end: Path(name + end).read_text(errors="replace").splitlines() if Path(name + end).exists() else []
    for sign in ("INT", "TERM", "KILL"):
        subprocess.run(["sudo", "pkill", f"-{sign}", "-x", "fs_usage"], timeout=30)
        for _ in range(30):
            if read(".count"): break
            time.sleep(0.2)
        if read(".count"): break
    return (read(".count") or ["NOT ENDED"])[0], read(".inside"), read(".others")

def control(folder):
    """Does the recorder see what it is meant to see? This process does it on purpose, and stands for the service."""
    record(os.getpid(), "control"); time.sleep(3)
    for n in range(5):
        for path in (folder / "sessions" / f"control-{n}", folder / "fold-fs/archived_sessions" / f"control-{n}"):
            try: os.lstat(path)
            except FileNotFoundError: pass
    time.sleep(3)
    total, inside, _ = recorded("control")
    print(f"RESULT control: {sum('control-' in l for l in inside)} of 10 calls into the mount seen, {total} calls in all", flush=True)
    for l in inside[:3]: print("   ", l[:200])

def watch_calls(pid):
    """look: every file call of the service itself, to see whether it goes into its own mount."""
    import atexit, collections
    record(pid, "service")
    def report():
        total, inside, others = recorded("service")
        print(f"RESULT look: {total} file calls of the service, {len(inside)} into its own mount", flush=True)
        kinds = collections.Counter((l.split()[1], re.sub(r"[0-9a-f]{6,}|\d+", "#", " ".join(w for w in l.split() if "/" in w))[-110:]) for l in inside if len(l.split()) > 1)
        for (call, path), count in kinds.most_common(40): print(f"  {count:6} {call:16} {path}", flush=True)
        print("  for example", *inside[:12], sep="\n    ", flush=True)
        print("  others, for example", *others[:4], sep="\n    ", flush=True)
    atexit.register(report)

# "aimed" kills the service within milliseconds of a change being asked for, and
# keeps it away for longer than the extension waits for most answers.
asked, aim = threading.Event(), {"kind": ""}
if MODE == "aimed":
    def aimed(owner, name):
        plain = getattr(owner, name)
        def call(*arguments):
            if aim["kind"] == name: asked.set()
            return plain(*arguments)
        setattr(owner, name, call)
    aimed(os, "truncate"); aimed(os, "replace"); aimed(Path, "unlink"); aimed(os, "pwrite")
    plain_open = open
    def open(path, mode="r", *arguments, **named):
        if aim["kind"] == "append" and mode == "ab": asked.set()
        return plain_open(path, mode, *arguments, **named)


class Trace(Mac):
    """One writer; stops at the first surprise and prints what both sides noted."""

    def run(self):
        import datetime, traceback
        rng = random.Random(self.seed)
        mine = list(self.content)[:12]
        for n in range(3000):
            path = rng.choice(mine)
            old, before = self.content[path], self.cut
            mark = os.path.getsize("trace.log")
            began = datetime.datetime.now()
            self.step(rng, mine)
            wrong = self.cut != before or self.problems
            if not wrong:
                for p in mine:
                    if self.content[p] is None and p.exists():
                        print("STILL THERE", p.name, self.history[p][-3:]); wrong = True
            if wrong:
                time.sleep(3)
                with open("trace.log", "rb") as f:
                    f.seek(mark); text = f.read().decode(errors="replace")
                print("RESULT trace: step", n, "began", began.time(), [(p.name, self.history[p][-2:]) for p in mine if self.history[p] and self.history[p][-1][0] > began.timestamp() - 0.01])
                print("--- service"); print(text[:14000])
                print("--- extension")
                print(subprocess.run(["/usr/bin/log", "show", "--info", "--debug", "--style", "compact", "--start", (began - datetime.timedelta(seconds=1)).strftime("%Y-%m-%d %H:%M:%S"),
                                      "--predicate", 'subsystem == "vip.jstar.codexfold.fskitprofileprobe.module"'], capture_output=True, text=True).stdout[:14000])
                print("--- serve.log"); print(Path("serve.log").read_text(errors="replace")[-3000:])
                os._exit(1)
        print("RESULT trace: 3000 steps, nothing wrong", flush=True)
        os._exit(0)


class Cost(Mac):
    """cost: nobody writes. How much processor time does folding many files and clearing their originals away take?"""
    def __init__(self, binary, seed, minutes, resource):
        self.binary, self.resource, self.service, self.up, self.end = binary, resource, None, True, time.time() + minutes * 60
        self.busy, self.started = {}, time.time()
        self.home = Home(800, seed, large=False)
        self.begin(self.home)

    def used(self):
        minutes, seconds = subprocess.run(["ps", "-o", "time=", "-p", str(self.service.pid)], capture_output=True, text=True).stdout.strip().rsplit(":", 1)
        return int(minutes.replace(":", "")) * 60 + float(seconds)

    def run(self):
        began, seen, shown = time.time(), 0, 0
        logs = self.home.store / "service/logs"; logs.mkdir(parents=True, exist_ok=True)
        while time.time() < self.end:
            folded, left, now = self.home.folded(), self.home.originals(), time.time() - began
            left = left if isinstance(left, int) else len(left)
            print(f"  {now:6.0f} s  folded {folded:4}  originals left {left:4}  processor {self.used():7.1f} s", flush=True)
            if folded and seen < 2 and now > 25 + seen * 45: seen += 1; self.service.send_signal(signal.SIGUSR2)
            for file in sorted(logs.glob("cpu-*.pprof"))[shown:]:
                if time.time() - file.stat().st_mtime < 34 and file.stat().st_size == 0: break
                shown += 1
                for more in (["-top", "-nodecount=12"], ["-top", "-cum", "-nodecount=90"]):
                    print("--- profile", shown, *more); print(subprocess.run(["go", "tool", "pprof", *more, str(self.binary), str(file)], capture_output=True, text=True).stdout[:16000], flush=True)
            if folded >= 800 and left == 0 and shown == seen: break
            time.sleep(5)
        before = self.used(); time.sleep(60)
        print(f"RESULT cost: folded {folded}, originals left {left}, after {now:.0f} s, processor {before:.1f} s; idle afterwards {self.used() - before:.2f} s per minute", flush=True)
        wrong = self.home.compare()
        print("RESULT cost: different files", wrong, flush=True)
        os._exit(bool(wrong))

(Cost if MODE == "cost" else Trace if MODE == "trace" else Mac)(Path(sys.argv[1]).resolve(), int(sys.argv[2]), float(sys.argv[3]), sys.argv[4]).run()
