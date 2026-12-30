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


def handles(pid, extra=0):
    kernel = c.WinDLL("kernel32", use_last_error=True)
    kernel.OpenProcess.restype = c.c_void_p
    query = c.c_void_p(kernel.OpenProcess(0x0400 | 0x0040 | 0x0010, 0, pid))
    if not query:
        raise c.WinError(c.get_last_error())
    snapshot, cursor = c.c_void_p(), c.c_void_p()
    try:
        # PSS_CAPTURE_HANDLES and PSS_CAPTURE_HANDLE_NAME_INFORMATION
        status = kernel.PssCaptureSnapshot(query, 4 | 8 | extra, 0, c.byref(snapshot))
        if status:
            raise c.WinError(status)
        status = kernel.PssWalkMarkerCreate(None, c.byref(cursor))
        if status:
            raise c.WinError(status)
        from collections import Counter
        groups = Counter()
        examined, files, matched = 0, 0, 0
        while True:
            item = Entry()
            status = kernel.PssWalkSnapshot(snapshot, 2, cursor, c.byref(item), c.sizeof(item))
            if status == 259:
                break
            if status:
                raise c.WinError(status)
            examined += 1
            kind = c.wstring_at(item.type_name, item.type_bytes // 2) if item.type_name else "unnamed"
            groups[kind, item.object_type, hex(item.flags), bool(item.name_bytes)] += 1
            if kind == "File" or item.object_type == 0:
                files += 1
                if item.name:
                    path = c.wstring_at(item.name, item.name_bytes // 2)
                    match = re.search(r"(?i)\\(?:fold-fs|(?:archived_)?sessions)(?:\\\d\d)?(?:\\file-\d{5}\.(?:bin|tmp))?$", path)
                    if match:
                        print("test mount path", match.group())
                        matched += 1
        print(f"pid {pid}: handles={examined}, files={files}, synthetic paths={matched}")
        print(groups)
        return matched
    finally:
        if cursor:
            kernel.PssWalkMarkerFree(cursor)
        if snapshot:
            kernel.PssFreeSnapshot(c.c_void_p(-1), snapshot)
        kernel.CloseHandle(query)



if __name__ == "__main__":
    base = Path(tempfile.mkdtemp()) / "fold-fs" / "sessions" / "01"
    base.mkdir(parents=True)
    child = subprocess.Popen([sys.executable, "-u", "-c",
                              "import sys,time; f = open(sys.argv[1], 'wb'); print('ready'); time.sleep(35)",
                              str(base / "file-00001.bin")], stdout=subprocess.PIPE)
    try:
        assert child.stdout.readline().strip() == b"ready"
        for flags in (0, 16, 48):
            handles(child.pid, flags)
    finally:
        child.kill()
