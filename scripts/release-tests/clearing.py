"""Bench only: what clearing about 1,000 old copies costs, with a CPU profile."""
from collections import Counter
from pathlib import Path
from time import monotonic, sleep, time
import os
import random
import sys
import tempfile

import pressure
from pressure import Service, WINDOWS, compare, run, wait_for

MODE = os.environ["MODE"]  # delete, replace: default settings. fast: as in the pressure test. pressure: that test itself
NORMAL = ["--enrollment-interval=5m", "--enrollment-stable-for=1h"]
FAST = ["--enrollment-interval=2s", "--enrollment-stable-for=1s"]
BENCH = Path(os.environ["CODEXFOLD_BENCH"])
TICK = 1e7 if WINDOWS else os.sysconf("SC_CLK_TCK")


class Measured(Service):
    flags = []

    def start(self, folding=True):
        if self.flags:
            base, self.command = self.command, self.command + self.flags
            folding = False
        try:
            super().start(folding)
        finally:
            if self.flags:
                self.command = base

    def show_errors(self, process):
        if MODE == "pressure":
            return super().show_errors(process)
        self.lines = getattr(self, "lines", [])
        with process.stderr as stream:
            for line in stream:
                self.lines.append(line)
                if not line.startswith(("PURGE ", "TIMING ", "WHOLE ", "CLEARED ")):
                    print(line, end="")

    def cpu(self):
        """Processor time of the service, and of its finished and running children."""
        if not WINDOWS:
            f = Path(f"/proc/{self.process.pid}/stat").read_text().rsplit(")", 1)[1].split()
            return (int(f[11]) + int(f[12])) / TICK, (int(f[13]) + int(f[14])) / TICK
        import ctypes as c
        k = c.WinDLL("kernel32", use_last_error=True)
        k.CreateJobObjectW.restype = c.c_void_p
        times = [c.c_uint64() for _ in range(4)]
        handle = c.c_void_p(int(self.process._handle))
        if getattr(self, "measured", None) is not self.process:
            self.job = c.c_void_p(k.CreateJobObjectW(None, None))
            if not k.AssignProcessToJobObject(self.job, handle):
                raise c.WinError(c.get_last_error())
            self.measured = self.process
        if not k.GetProcessTimes(handle, *map(c.byref, times)):
            raise c.WinError(c.get_last_error())
        own = times[2].value + times[3].value
        info = (c.c_int64 * 6)()
        if not k.QueryInformationJobObject(self.job, 1, c.byref(info), 48, None):
            raise c.WinError(c.get_last_error())
        # Only differences are used, so the time before it joined the job does not matter.
        return own / TICK, (info[0] + info[1] - own) / TICK

    def rest(self, result):
        self.cpu()
        (BENCH / "start").touch()
        begin = self.cpu()
        began = time()
        try:
            super().rest(result)
        finally:
            end = self.cpu()
            report_profile(self)
            print(f"BENCH pressure rest: service={end[0]-begin[0]:.1f}s children={end[1]-begin[1]:.1f}s in {time()-began:.0f}s", flush=True)
            summary(began)
        sys.exit(0)


def report_profile(service):
    (BENCH / "stop").touch()
    wait_for("profile", (BENCH / "written").exists, timeout=60)


def summary(since):
    kinds = Counter()
    wall = Counter()
    chosen = []
    for note in BENCH.glob("child-*.txt"):
        started, took, what = note.read_text().split(" ", 2)
        if int(started) < since * 1000:
            continue
        kinds[what] += 1
        wall[what] += int(took)
        chosen.append(note.with_suffix(".pprof"))
    for what, n in kinds.most_common():
        print(f"BENCH child {what}: {n} times, {wall[what]/1000:.1f}s wall")
    (BENCH / "children.list").write_text("\n".join(p.name for p in chosen))


def real_hour(service, files, waiting, began):
    """Default settings: the replaced files must wait an hour, and be folded after it."""
    first = None
    left = waiting()
    while left and monotonic() - began < 80 * 60:
        sleep(5)
        now = waiting()
        if now != left:
            minutes = (monotonic() - began) / 60
            first = first or minutes
            print(f"BENCH after {minutes:.1f} minutes: {now} of {len(files)} still wait", flush=True)
            left = now
    compare(files, service.history)
    service.check_store()
    compare(files, service.history)
    if left or first < 60:
        raise AssertionError(f"first folded after {first} minutes, {left} left")
    print(f"BENCH verified, first folded after {first:.1f} minutes", flush=True)


def every_minute(service, files, content, waiting, began, first):
    """A program replaces 100 files every minute, for 15 minutes."""
    chosen = list(files)[:100]
    most = 0
    for minute in range(15):
        for path in chosen:
            files[path] = content()
            fresh = path.with_suffix(".tmp")
            fresh.write_bytes(files[path])
            os.replace(fresh, path)
        while monotonic() < began + 60 * (minute + 1):
            sleep(2)
            left = waiting()
            most = max(most, service.counts()[0] - (len(files) - left))
        cpu = service.cpu()
        print(f"BENCH minute {minute+1}: unfolded={left} old={service.counts()[0]-(len(files)-left)} "
              f"service={cpu[0]-first[0]:.1f}s children={cpu[1]-first[1]:.1f}s", flush=True)
    folds = sum(line.startswith("TIMING ok=true") for line in service.lines)
    print(f"BENCH 15 minutes: folds={folds} most_old={most} service={cpu[0]-first[0]:.1f}s children={cpu[1]-first[1]:.1f}s")
    report_profile(service)
    compare(files, service.history)
    service.check_store()
    compare(files, service.history)
    print("BENCH verified", flush=True)


def main():
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("only on a disposable GitHub runner")
    BENCH.mkdir(parents=True, exist_ok=True)
    if MODE == "pressure":
        pressure.Service = Measured
        pressure.main()
        return
    binary = Path(sys.argv[1]).resolve(strict=True)
    home = Path(tempfile.mkdtemp(prefix="fold-clear-")).resolve()
    os.environ["CODEX_HOME"] = str(home)
    (home / "archived_sessions").mkdir()
    rng = random.Random(501)
    pieces = [rng.randbytes(1400) for _ in range(200)]
    content = lambda: b"".join(rng.choices(pieces, k=rng.randint(5, 40)))
    count = int(os.environ["COUNT"])
    files = {}
    for i in range(count):
        path = home / "sessions" / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = content()
        path.write_bytes(files[path])
    ordinary = [home / "fold-native" / path.relative_to(home) for path in files]
    service = Measured(binary, home)

    def waiting():
        if service.process.poll() is not None:
            raise RuntimeError("service exited")
        return sum(os.path.lexists(path) for path in ordinary)

    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("first fold", lambda: service.counts()[0] >= count and waiting() == 0, timeout=3600)
        service.quiet()
        service.stop()
        service.flags = FAST if MODE == "fast" else NORMAL
        service.start()
        compare(files, service.history)
        service.cpu()
        sleep(20)
        a, t = service.cpu(), monotonic()
        sleep(60)
        b = service.cpu()
        print(f"BENCH before: counts={service.counts()} service={100*(b[0]-a[0])/(monotonic()-t):.1f}% children={100*(b[1]-a[1])/(monotonic()-t):.1f}%")
        service.lines.clear()
        (BENCH / "start").touch()
        sleep(1.5)
        began, first = monotonic(), service.cpu()
        since = time()
        for path in list(files) if MODE != "minute" else ():
            if MODE == "delete":
                path.unlink()
                files[path] = None
            else:
                files[path] = content()
                fresh = path.with_suffix(".tmp")
                fresh.write_bytes(files[path])
                os.replace(fresh, path)
        print(f"BENCH made the old copies in {monotonic()-began:.1f}s", flush=True)
        if MODE == "hour":
            return real_hour(service, files, waiting, began)
        if MODE == "minute":
            return every_minute(service, files, content, waiting, began, first)
        cleared = None
        previous = (began, *first)
        report = began + 10
        end = began + 50 * 60
        while monotonic() < end:
            sleep(2)
            left = 0 if MODE == "delete" else waiting()
            states = service.counts()
            old = states[0] - (0 if MODE == "delete" else count - left)
            now, cpu = monotonic(), service.cpu()
            if now >= report or (cleared is None and not left and not old):
                print(f"BENCH t={now-began:.0f} unfolded={left} old={old} originals={states[1]} loose={states[2]} "
                      f"service={100*(cpu[0]-previous[1])/(now-previous[0]):.0f}% children={100*(cpu[1]-previous[2])/(now-previous[0]):.0f}%", flush=True)
                previous, report = (now, *cpu), now + (10 if now - began < 120 else 30)
            if cleared is None and now - began > 10 and not left and not old:
                cleared = now - began
                print(f"BENCH cleared in {cleared:.0f}s: service={cpu[0]-first[0]:.1f}s children={cpu[1]-first[1]:.1f}s "
                      f"per copy {1000*(sum(cpu)-sum(first))/count:.0f}ms", flush=True)
                report_profile(service)
                # Packing what is left takes a full round more.
                end = now + (60 if MODE == "fast" else 330)
        cpu = service.cpu()
        if cleared is None:
            print("BENCH not cleared")
            report_profile(service)
        print(f"BENCH whole time {monotonic()-began:.0f}s: service={cpu[0]-first[0]:.1f}s children={cpu[1]-first[1]:.1f}s counts={service.counts()}")
        rows = [dict(x.split("=") for x in line.split()[1:]) for line in service.lines if line.startswith("PURGE ")]
        done = [x for x in rows if x["purged"] == "true"]
        for name, some in (("finished", done), ("unfinished", [x for x in rows if x["purged"] != "true"])):
            for key in ("ms", "cpu_ms", "writes"):
                values = sorted(int(x[key]) for x in some) or [0]
                print(f"BENCH purges {name}={len(some)} {key} total={sum(values)} median={values[len(values)//2]} max={values[-1]}")
        passes = [dict(x.split("=") for x in line.split()[1:]) for line in service.lines if line.startswith("CLEARED ")]
        print(f"BENCH passes={len(passes)} sessions={sum(int(x['sessions']) for x in passes)} ms={sum(int(x['ms']) for x in passes)}")
        summary(since)
        compare(files, service.history)
        service.check_store()
        compare(files, service.history)
        print("BENCH verified", flush=True)
    finally:
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    if WINDOWS:
        import windows_stop
        if windows_stop.JOURNAL not in os.environ:
            sys.exit(windows_stop.supervise([sys.executable, "-u", *sys.argv]))
    main()
