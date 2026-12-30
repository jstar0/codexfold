"""Keep the Actions log and time limit outside the process doing mount I/O."""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent


def run(args, limit=60, end=17 * 60):
    directory = Path(tempfile.mkdtemp(prefix="kill-log-"))
    events = directory / "events"
    events.touch()
    log = directory / "pressure.log"
    start = time.monotonic()
    probes, live = [], None
    deadline = start + end
    with log.open("wb", buffering=0) as out, log.open("rb") as source, events.open("rb") as records:
        worker = subprocess.Popen(args, stdin=subprocess.DEVNULL, stdout=out, stderr=out,
                                  env={**os.environ, "KILL_EVENTS": str(events)})

        def drain():
            data = source.read(1024 * 256)
            if data:
                sys.stdout.buffer.write(data)
                sys.stdout.flush()
            return bool(data)

        pending = b""
        diagnosing = False
        try:
            while True:
                status = worker.poll()
                drain()
                now = time.monotonic()
                pending += records.read()
                while b"\n" in pending:
                    line, pending = pending.split(b"\n", 1)
                    what, pid, then = json.loads(line)
                    if what == "stop":
                        live = pid
                        deadline = min(then + limit, start + end)
                        diagnosing = False
                    elif what == "exited" and pid == live:
                        print(f"observed pid {pid} exit after {then - stop:.3f}s", flush=True)
                        live = None
                        deadline = start + end
                    if what == "stop":
                        stop = then
                if status is not None:
                    while drain() and time.monotonic() < deadline:
                        pass
                    return status
                if now >= deadline:
                    print(f"hard timeout, pid={live}, stop limit={limit}s, elapsed={now-start:.2f}s", flush=True)
                    return 124
                if live and not diagnosing and now - stop >= min(8, limit / 4):
                    diagnosing = True
                    print(f"waiting for test service {live}, capturing thread waits and test file handles", flush=True)
                    for what in ("threads", "handles"):
                        probes.append(subprocess.Popen([sys.executable, "-u", HERE / "diag.py", what, str(live)],
                                                       stdin=subprocess.DEVNULL, stdout=out, stderr=out))
                time.sleep(0.05)
        finally:
            for child in [worker] + probes:
                if child.poll() is None:
                    try:
                        child.kill()
                    except OSError as e:
                        print("failed to stop test child", e, flush=True)
            # Never wait on a process or pipe after its deadline.


if __name__ == "__main__":
    if os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted" or os.environ.get("GITHUB_ACTIONS") != "true":
        raise SystemExit("only on a disposable GitHub runner")
    if sys.argv[1] == "--fixture":
        base = Path(tempfile.mkdtemp()) / "fold-fs" / "sessions" / "01"
        base.mkdir(parents=True)
        with (base / "file-00001.bin").open("wb"):
            import json
            with open(os.environ["KILL_EVENTS"], "a") as stream:
                print(json.dumps(["stop", os.getpid(), time.monotonic()]), file=stream)
            time.sleep(100)
    elif sys.argv[1] == "--test":
        before = time.monotonic()
        code = run([sys.executable, "-u", __file__, "--fixture"], 7, 12)
        assert code == 124 and time.monotonic() - before < 10, code
        print("expected timeout and diagnostics completed within the deadline")
    else:
        sys.exit(run([sys.executable, "-u", HERE.parent / "scripts/release-tests/pressure.py", sys.argv[1]]))
