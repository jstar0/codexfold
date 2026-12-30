"""Keep Windows service shutdown on a deadline, even when mount I/O hangs."""
from contextlib import contextmanager
import ctypes as c
from ctypes import wintypes as w
import msvcrt
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Timer
from time import monotonic, sleep

JOURNAL = "CODEXFOLD_TEST_STOPS"


def supervise(command, timeout=60):
    # Only the supervisor inherits the runner's pipes. A killed service can
    # keep a pipe open, and the writers themselves can be stuck on the mount.
    directory = Path(tempfile.mkdtemp(prefix="fold-watch-"))
    events, log = directory / "stops", directory / "output"
    events.touch()
    with log.open("wb") as out, log.open("rb") as source, events.open("rb") as stops:
        worker = subprocess.Popen(command, stdin=subprocess.DEVNULL, stdout=out,
                                  stderr=subprocess.STDOUT, env={**os.environ, JOURNAL: str(events)})
        pending, pid = b"", 0
        try:
            while True:
                status = worker.poll()
                block = source.read(256 * 1024)
                if block:
                    sys.stdout.buffer.write(block)
                    sys.stdout.flush()
                pending += stops.read()
                while b"\n" in pending:
                    line, pending = pending.split(b"\n", 1)
                    number, start = line.split()
                    pid, deadline = int(number), float(start) + timeout
                if pid and monotonic() >= deadline:
                    print(f"Timed out after {timeout}s stopping Windows service {pid}", flush=True)
                    return 124
                if status is not None and not block:
                    if not status and (pid or pending):
                        raise RuntimeError("Windows service shutdown was not confirmed")
                    return status
                if not block:
                    sleep(0.1)
        finally:
            if worker.poll() is None:
                worker.kill()
                try:
                    worker.wait(timeout=0.5)
                except subprocess.TimeoutExpired:
                    # The worker can also have outstanding I/O on the mount.
                    print(f"Windows test worker {worker.pid} is still exiting", flush=True)


def record(pid):
    with open(os.environ[JOURNAL], "ab") as stream:
        stream.write(f"{pid} {monotonic()}\n".encode("ascii"))


@contextmanager
def stopping(process, volume):
    record(process.pid)
    # Start diagnostics before the deadline. Even a file name query can block.
    timer = Timer(50, diagnose, args=(process, volume))
    timer.daemon = True
    timer.start()
    try:
        yield
        record(0)
    finally:
        timer.cancel()


def diagnose(process, volume):
    if process.poll() is not None:
        print(f"Service {process.pid} exited but the log is still open", flush=True)
        return
    print(f"Still waiting for Windows service {process.pid}", flush=True)
    command = (f"$p = Get-Process -Id {process.pid} -ErrorAction Stop; "
               'foreach ($t in $p.Threads) { $state = $t.ThreadState; $why = ""; '
               'if ($state -eq "Wait") { $why = $t.WaitReason }; '
               'Write-Output "thread $($t.Id) state $state wait reason $why" }')
    threads = subprocess.Popen(["pwsh", "-NoProfile", "-NonInteractive", "-Command", command])
    if volume:
        try:
            open_paths(process, volume)
        except OSError as err:
            print("Cannot inspect open files on the test mount", err, flush=True)
    try:
        threads.wait(timeout=5)
    except subprocess.TimeoutExpired:
        threads.kill()


# processsnapshot.h PSS_HANDLE_ENTRY on the x64 runner. The final union is unused.
class HandleEntry(c.Structure):
    _fields_ = [("handle", w.HANDLE), ("flags", w.DWORD), ("kind", w.DWORD),
                ("at", w.FILETIME), ("attributes", w.DWORD), ("access", w.DWORD),
                ("counts", w.DWORD * 4), ("created", w.FILETIME),
                ("length", w.WORD), ("type_name", w.LPCWSTR),
                ("name_length", w.WORD), ("name", w.LPCWSTR),
                ("type_specific", c.c_ulonglong * 6)]


k = c.WinDLL("kernel32", use_last_error=True)


def file_name(handle):
    path = c.create_unicode_buffer(32768)
    # FILE_NAME_OPENED | VOLUME_NAME_NT. Avoid traversing the mount.
    length = k.GetFinalPathNameByHandleW(handle, path, len(path), 8 | 2)
    if not 0 < length < len(path):
        raise c.WinError(c.get_last_error())
    return path.value


def volume_name(stream):
    # Remember the actual device while healthy. The same relative name may
    # also exist in the backing directory, on a different volume.
    try:
        name = file_name(w.HANDLE(msvcrt.get_osfhandle(stream.fileno())))
        return name.rpartition("\\")[0] + "\\"
    except OSError as err:
        print("Cannot determine the test mount volume", err, flush=True)
        return None


def open_paths(child, volume):
    service = w.HANDLE(int(child._handle))
    current = w.HANDLE(-1)
    snapshot, marker = w.HANDLE(), w.HANDLE()
    paths = []
    skipped = 0

    def check(status):
        if status:
            raise c.WinError(status)

    # Use Popen's own handle. Capture only the handle table and names.
    check(k.PssCaptureSnapshot(service, 4 | 8, 0, c.byref(snapshot)))
    try:
        check(k.PssWalkMarkerCreate(None, c.byref(marker)))
        entry = HandleEntry()
        while True:
            result = k.PssWalkSnapshot(snapshot, 2, marker, c.byref(entry), c.sizeof(entry))
            if result == 259:  # ERROR_NO_MORE_ITEMS
                break
            check(result)
            if not (entry.flags & 1) or entry.type_name != "File":
                continue
            # Ask for no access to the data. PSS gives the type but no file name.
            file = w.HANDLE()
            if not k.DuplicateHandle(service, w.HANDLE(entry.handle), current, c.byref(file), 0, 0, 0):
                skipped += 1
                continue
            try:
                if k.GetFileType(file) != 1:  # FILE_TYPE_DISK
                    continue
                try:
                    name = file_name(file)
                except OSError:
                    skipped += 1
                    continue
                if name.lower().startswith(volume.lower()):
                    name = name[len(volume):]
                    print("test path held open", repr(name), flush=True)
                    paths.append(name)
            finally:
                k.CloseHandle(file)
    finally:
        if marker:
            k.PssWalkMarkerFree(marker)
        k.PssFreeSnapshot(current, snapshot)
    print(f"pid {child.pid}: {len(paths)} test paths, {skipped} handles unavailable", flush=True)
    return paths
