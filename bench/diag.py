"""Inspect only the generated fixture or the service started by this test."""
import ctypes as c
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import time

# processsnapshot.h. All the comparison jobs run on Windows x64.
class Entry(c.Structure):
    _fields_ = [
        ("handle", c.c_void_p), ("flags", c.c_ulong), ("object_type", c.c_ulong),
        ("capture_attributes_counts_creation", c.c_ulong * 10),
        ("type_bytes", c.c_ushort), ("type_name", c.c_void_p),
        ("name_bytes", c.c_ushort), ("name", c.c_void_p),
        ("details", c.c_uint64 * 6),
    ]


def handles(pid):
    kernel = c.WinDLL("kernel32", use_last_error=True)
    kernel.OpenProcess.restype = c.c_void_p
    query = c.c_void_p(kernel.OpenProcess(0x0400 | 0x0040 | 0x0010, 0, pid))
    if not query:
        raise c.WinError(c.get_last_error())
    snapshot, cursor = c.c_void_p(), c.c_void_p()
    try:
        # PSS_CAPTURE_HANDLES and PSS_CAPTURE_HANDLE_NAME_INFORMATION
        status = kernel.PssCaptureSnapshot(query, 4 | 8, 0, c.byref(snapshot))
        if status:
            raise c.WinError(status)
        status = kernel.PssWalkMarkerCreate(None, c.byref(cursor))
        if status:
            raise c.WinError(status)
        examined, files, matched = 0, 0, 0
        while True:
            item = Entry()
            status = kernel.PssWalkSnapshot(snapshot, 2, cursor, c.byref(item), c.sizeof(item))
            if status == 259:
                break
            if status:
                raise c.WinError(status)
            examined += 1
            if item.type_name and c.wstring_at(item.type_name, item.type_bytes // 2) == "File":
                files += 1
                if item.name:
                    path = c.wstring_at(item.name, item.name_bytes // 2)
                    match = re.search(r"(?i)\\(?:fold-fs|(?:archived_)?sessions)(?:\\\d\d)?(?:\\file-\d{5}\.(?:bin|tmp))?$", path)
                    if match:
                        print("test mount path", match.group())
                        matched += 1
        print(f"pid {pid}: handles={examined}, files={files}, synthetic paths={matched}")
        return matched
    finally:
        if cursor:
            kernel.PssWalkMarkerFree(cursor)
        if snapshot:
            kernel.PssFreeSnapshot(c.c_void_p(-1), snapshot)
        kernel.CloseHandle(query)


def threads(pid):
    subprocess.run(["pwsh", "-NoProfile", "-NonInteractive", "-Command",
                    f"$p=Get-Process -Id {pid} -ErrorAction Stop; "
                    'foreach ($t in $p.Threads) { $state=$t.ThreadState; $why=""; '
                    'if ($state -eq "Wait") { try { $why=$t.WaitReason } catch { $why="unknown" } }; '
                    'Write-Output "pid $($p.Id) thread $($t.Id) state $state wait reason $why" }'],
                   check=True, timeout=6)


if __name__ == "__main__":
    if sys.argv[1] == "fixture":
        base = Path(tempfile.mkdtemp()) / "fold-fs" / "sessions" / "01"
        base.mkdir(parents=True)
        with (base / "file-00001.bin").open("wb"):
            print("fixture ready")
            time.sleep(60)
    else:
        {"threads": threads, "handles": handles}[sys.argv[1]](int(sys.argv[2]))
