"""Suspends every codexfold.exe on a disposable GitHub runner."""
import ctypes, os, subprocess
from ctypes import wintypes

assert os.environ.get("GITHUB_ACTIONS") == "true"
kernel = ctypes.WinDLL("kernel32", use_last_error=True)
kernel.OpenProcess.restype = wintypes.HANDLE
rows = subprocess.run(["tasklist", "/FI", "IMAGENAME eq codexfold.exe", "/FO", "CSV", "/NH"], capture_output=True, text=True).stdout
pids = [int(row.split('","')[1]) for row in rows.splitlines() if row.startswith('"')]
assert pids
for pid in pids:
    handle = kernel.OpenProcess(0x0800, False, pid)
    print("suspended", pid, ctypes.WinDLL("ntdll").NtSuspendProcess(wintypes.HANDLE(handle)))
