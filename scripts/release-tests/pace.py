"""Measure a single replacement pass and verify all the files on a disposable runner."""
from pathlib import Path
from time import monotonic, sleep
import os
import random
import sys
import tempfile

from pressure import Service, compare, run, wait_for, ordinary_directory, WINDOWS


def seconds(process):
    if WINDOWS:
        import ctypes as c
        times = [c.c_uint64() for _ in range(4)]
        if not c.windll.kernel32.GetProcessTimes(c.c_void_p(int(process._handle)), *map(c.byref, times)):
            raise c.WinError()
        return (times[2].value + times[3].value) / 1e7
    status = Path(f"/proc/{process.pid}/stat").read_text().rsplit(")", 1)[1].split()
    return (int(status[11]) + int(status[12])) / os.sysconf("SC_CLK_TCK")


def main():
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("only on a disposable GitHub runner")
    binary = Path(sys.argv[1]).resolve(strict=True)
    home = Path(tempfile.mkdtemp(prefix="fold-pace-")).resolve()
    os.environ["CODEX_HOME"] = str(home)
    (home / "archived_sessions").mkdir()
    rng = random.Random(7)
    files = {}
    targets = []
    for i in range(100):
        path = home / "sessions" / f"{i % 12:02}" / f"file-{i:05}.bin"
        path.parent.mkdir(parents=True, exist_ok=True)
        files[path] = rng.randbytes(30 * 1024)
        path.write_bytes(files[path])
        targets.append(home / "fold-native" / path.relative_to(home))
    profile = Path(os.environ["PACE_PROFILE"]) / "ready"
    service = Service(binary, home)

    def remaining():
        if service.process.poll() is not None:
            raise RuntimeError("service exited")
        count = 0
        for path in targets:
            try:
                path.lstat()
                count += 1
            except FileNotFoundError:
                pass
        return count

    try:
        service.start()
        run(binary, "fs", "namespace", "activate", "--apply")
        wait_for("first fold", lambda: service.counts()[0] >= len(files) and remaining() == 0, timeout=480)
        compare(files, service.history)
        for path in files:
            files[path] = rng.randbytes(30 * 1024)
            fresh = path.with_suffix(".tmp")
            fresh.write_bytes(files[path])
            os.replace(fresh, path)
        profile.touch()
        cpu0 = prev_cpu = seconds(service.process)
        began = previous = monotonic()
        first_minute, finished = None, None
        print("PACE starting", remaining(), "replacements left")
        until = began + 10
        while True:
            sleep(0.5)
            left = remaining()
            now = monotonic()
            if not left and finished is None:
                finished = now - began
                print("PACE folded all", round(finished, 2), "seconds")
            if now >= until:
                cpu = seconds(service.process)
                print(f"PACE t={now-began:.2f} left={left} service_cpu={100*(cpu-prev_cpu)/(now-previous):.2f}%")
                prev_cpu, previous = cpu, now
                until += 10
                if first_minute is None and now - began >= 60:
                    first_minute = 100*(cpu-cpu0)/(now-began)
                    print(f"PACE first minute service_cpu={first_minute:.2f}%")
            if finished is not None and first_minute is not None:
                break
            if now - began > 720:
                raise TimeoutError(f"still waiting for {left} replacements")
        compare(files, service.history)
        profile.unlink()
        sleep(12)
        service.check_store()
        compare(files, service.history)
        restored = run(binary, "fs", "restore-all", "--apply", timeout=600)
        print(restored)
        if not {"failed=0", "managed_left=0", "ready_to_deactivate=true"} <= set(restored.split()):
            raise AssertionError("incomplete restore")
        compare(files, service.history)
        service.stop()
        run(binary, "fs", "namespace", "deactivate", "--apply")
        assert all(ordinary_directory(home / name) for name in ("sessions", "archived_sessions"))
        compare(files, service.history)
        print(f"PACE verified {len(files)} files after deactivation, first_minute={first_minute:.2f}% time={finished:.2f}s")
    finally:
        if service.process is not None and service.process.poll() is None:
            service.stop()


if __name__ == "__main__":
    if WINDOWS:
        import windows_stop
        if windows_stop.JOURNAL not in os.environ:
            sys.exit(windows_stop.supervise([sys.executable, "-u", *sys.argv]))
    main()
