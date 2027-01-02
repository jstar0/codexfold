import ctypes, os, pathlib, subprocess, sys, time
from PIL import ImageGrab, ImageChops, Image
windows = os.name == "nt"
if windows: ctypes.windll.shcore.SetProcessDpiAwareness(2)
else: wm = subprocess.Popen(["openbox"]); time.sleep(1)

def box():
    from ctypes import wintypes
    u = ctypes.windll.user32; r = wintypes.RECT(); found = []
    @ctypes.WINFUNCTYPE(ctypes.c_bool, wintypes.HWND, wintypes.LPARAM)
    def one(w, _):
        t = ctypes.create_unicode_buffer(99); u.GetWindowTextW(w, t, 99)
        pid = wintypes.DWORD(); u.GetWindowThreadProcessId(w, ctypes.byref(pid))
        if u.IsWindowVisible(w) and pid.value == app.pid and t.value: found.append(w)
        return True
    u.EnumWindows(one, 0)
    u.SetWindowPos(found[0], -1, 20, 10, 0, 0, 1)
    time.sleep(1)
    ctypes.windll.dwmapi.DwmGetWindowAttribute(wintypes.HWND(found[0]), 9, ctypes.byref(r), ctypes.sizeof(r))
    return r.left, r.top, r.right, r.bottom

for dark in (False, True):
    if windows:
        subprocess.run(["reg", "add", r"HKCU\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize", "/v", "AppsUseLightTheme", "/t", "REG_DWORD", "/d", str(int(not dark)), "/f"], check=True)
    else:
        f = pathlib.Path.home() / ".config/gtk-3.0/settings.ini"; f.parent.mkdir(parents=True, exist_ok=True)
        f.write_text("[Settings]\ngtk-theme-name=" + ("Adwaita-dark" if dark else "Adwaita") + "\n")
    for line in sorted(pathlib.Path("lines").glob("*.json")):
        app = subprocess.Popen([sys.argv[1], "--window"], stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        print(app.stdout.readline())
        app.stdin.write(line.read_bytes()); app.stdin.flush(); time.sleep(3)
        if windows: picture = ImageGrab.grab(box())
        else:
            picture = ImageGrab.grab(xdisplay=os.environ["DISPLAY"])
            around = ImageChops.difference(picture.convert("RGB"), Image.new("RGB", picture.size, picture.convert("RGB").getpixel((0, picture.height - 1)))).getbbox()
            picture = picture.crop(around)
        name = f"pictures/{'windows' if windows else 'linux'}-{line.stem}-{'dark' if dark else 'light'}.png"
        picture.save(name); print(name, picture.size)
        app.stdin.close(); app.wait(20)
