"""Look for generated mount paths held open by this test's own child."""
import ctypes as c
from ctypes import wintypes as w


# Prefix of processsnapshot.h PSS_HANDLE_ENTRY through TypeName.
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
    import msvcrt
    return file_name(w.HANDLE(msvcrt.get_osfhandle(stream.fileno()))).rsplit("\\",1)[0] + "\\"


def open_paths(child, volume):
    service = w.HANDLE(int(child._handle))
    current = w.HANDLE(-1)
    snapshot, marker = w.HANDLE(), w.HANDLE()
    paths = []
    skipped = 0

    def check(status):
        if status:
            raise c.WinError(status)

    # This is the handle retained by Popen, not a PID lookup.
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
