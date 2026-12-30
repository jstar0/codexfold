"""Run these on the same disposable Windows runner as the kill workload."""
from contextlib import chdir
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory
from time import monotonic
import unittest

import windows_stop as guard


class Stops(unittest.TestCase):
    def worker(self, source):
        with chdir(Path(__file__).resolve().parent):
            return guard.supervise([sys.executable, "-u", "-c",
                                    "import os, time, windows_stop as w\n" + source], timeout=1)

    def test_worker_that_leaves_a_stop_unconfirmed(self):
        with self.assertRaisesRegex(RuntimeError, "not confirmed"):
            self.worker("w.record(os.getpid())")

    def test_one_deadline_per_stop_and_nonzero_status(self):
        self.assertEqual(self.worker("""
for i in range(2):
    w.record(os.getpid())
    w.record(0)
    time.sleep(0.6)
raise SystemExit(17)
"""), 17)

    def test_blocked_worker(self):
        before = monotonic()
        self.assertEqual(self.worker("""
w.record(os.getpid())
time.sleep(30)
"""), 124)
        self.assertLess(monotonic() - before, 10)

    def test_only_files_on_the_test_mount(self):
        with TemporaryDirectory() as folder:
            mount = Path(folder) / "fold-fs"
            mount.mkdir()
            with (mount / ".codexfold-health").open("wb") as health:
                volume = guard.volume_name(health)
            self.assertTrue(volume)
            child = subprocess.Popen([sys.executable, "-u", "-c",
                                      "import sys,time; a,b=[open(s,'wb') for s in sys.argv[1:]];"
                                      "print('ready'); time.sleep(30)",
                                      mount / "sample", Path(folder) / "sample"], stdout=subprocess.PIPE)
            try:
                self.assertEqual(child.stdout.readline().strip(), b"ready")
                self.assertEqual(guard.open_paths(child, volume), ["sample"])
            finally:
                child.kill()
                child.wait(timeout=10)
                child.stdout.close()


if __name__ == "__main__":
    unittest.main()
