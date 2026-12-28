"""rest.py CODEXFOLD LABEL SEED MINUTES REST: kills while programs write, then nobody writes any more: how soon does the service come to rest, and what is it busy with?"""
import sys
from pathlib import Path
source = (Path(__file__).parent / "bench.py").read_text().rsplit("\nmain()", 1)[0]
hook = '        self.stage = "the last comparison", time.time() + 200\n'
assert source.count(hook) == 1
exec(compile(source.replace(hook, "        self.rest()\n" + hook), "bench.py", "exec"))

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

class Rest(Crash):
    def rest(self):
        minutes = float(sys.argv[5])
        self.stage = "coming to rest", time.time() + minutes * 60 + 120
        counts = lambda: f"{self.home.folded()}/{self.home.originals()}/{self.home.loose()}"
        generations(self.label + " when the writing ends", self.home.store)
        before, shares = cpu_ms(), []
        for n in range(int(minutes * 6)):
            if n == int(minutes * 6) - 5:
                os.kill(int(show("MainPID")), signal.SIGUSR2)
            time.sleep(10)
            now = cpu_ms(); shares.append(f"{(now - before) / 100:.0f}"); before = now
            if n % 6 == 5: shares.append(f"[{counts()}]")
        print(f"RESULT rest {self.label}: % of one core in each 10 s [folded/originals/loose]: {' '.join(shares)}", flush=True)
        generations(self.label + " after the rest", self.home.store)
        files = [p for p in self.content if self.content[p] is not None]
        print(f"RESULT rest {self.label}: {len(files)} files, {self.home.folded()} folded, {len(list((self.home.store / 'fs/deletions').glob('*.json')))} deletions noted", flush=True)
        for file in (self.home.store / "service/logs").glob("cpu-*.pprof"):
            for more in (["-top"], ["-top", "-cum"]):
                print("--- profile", *more); print(run("go", "tool", "pprof", *more, "-nodecount=60", self.binary, file, check=False).stdout[:9000], flush=True)
        self.explain()

Rest(sys.argv[2], Path(sys.argv[1]).resolve(), int(sys.argv[3]), float(sys.argv[4])).run()
