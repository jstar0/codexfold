"""Exercise the real 60-second path, including a child holding the test log open."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from unittest.mock import patch

project = Path.cwd() / "candidate"
sys.path.insert(0, str(project / "scripts" / "release-tests"))
import pressure
import windows_stop as guard


def worker():
    root = Path(tempfile.mkdtemp(prefix="fold-hold-"))
    service = pressure.Service("fixture", root)
    service.mount.mkdir()
    with (service.mount / ".codexfold-health").open("wb") as stream:
        service.volume = guard.volume_name(stream)
    # Keep stdout and stderr and a generated file open until the worker disappears.
    ready = root / "ready"
    service.process = subprocess.Popen([
        sys.executable, "-u", "-c",
        "from pathlib import Path; import sys; "
        "file=open(sys.argv[1],'wb'); Path(sys.argv[2]).touch(); "
        "print('fixture waiting'); sys.stdin.buffer.read()",
        service.mount / "held-00001.bin", ready], stdin=subprocess.PIPE)
    pressure.wait_for("fixture startup", ready.exists, 10)
    try:
        with patch.object(service.process, "kill", return_value=None):
            service.stop(crash=True)
    finally:
        if service.process is not None:
            raise AssertionError("would try another stop")


if __name__ == "__main__":
    assert os.environ["RUNNER_ENVIRONMENT"] == "github-hosted"
    if "worker" in sys.argv:
        worker()
    elif "watch" in sys.argv:
        sys.exit(guard.supervise([sys.executable, "-u", __file__, "worker"]))
    else:
        start = time.monotonic()
        run = subprocess.run([sys.executable, "-u", __file__, "watch"], stdout=subprocess.PIPE,
                             stderr=subprocess.STDOUT, text=True, timeout=78)
        print(run.stdout)
        duration = time.monotonic() - start
        print("guard status", run.returncode, "seconds", duration)
        assert 59 <= duration < 70
        assert run.returncode in (1,124)
        assert "held-00001.bin" in run.stdout and "wait reason" in run.stdout
        assert "would try another stop" not in run.stdout
        assert "Timed out after 60s" in run.stdout or "TimeoutExpired" in run.stdout
