"""What a program is told, and what is true, when the service is away for 15 s in the
middle of one operation. Each operation gets an absence of its own."""
import os, signal, subprocess, sys, time
from pathlib import Path
binary, w, res = sys.argv[1], Path(sys.argv[2]), sys.argv[3]
mount, native = w / "mount", w / "native"
AWAY = 15
log = open("away-serve.log", "ab", buffering=0)

def serve():
    began = time.time()
    p = subprocess.Popen([binary, "fs", "serve", "--apply", "--canonical-namespace", "--frontend", "native-fskit", "--codex-home", str(w / "home"), "--store", str(w / "store"),
                          "--mount", str(mount), "--native-root", str(native), "--fskit-resource", res], stdout=log, stderr=log)
    while time.time() < began + 60:
        if (Path(res) / "descriptor.bin").stat().st_mtime >= began: return p
        time.sleep(0.05)
    sys.exit("the service does not start")

subprocess.run(["pkill", "-9", "-f", "fs serve"]); time.sleep(1)
service = serve(); time.sleep(3)
day = mount / "sessions/2026/01/02"; day.mkdir(parents=True, exist_ok=True)
real = native / "sessions/2026/01/02"
wrong = 0

# Names the kernel remembers as missing: files that appear behind the mount.
slow = []
for n in range(20):
    seen, made = day / f"late{n}", real / f"late{n}"
    assert not seen.exists()
    made.mkdir() if n % 4 == 3 else made.write_bytes(b"late")
    began = time.time()
    while not seen.exists() and time.time() < began + 8: time.sleep(0.02)
    slow.append(round(time.time() - began, 2)); wrong += not seen.exists()
    if n % 4 != 3 and seen.exists() and seen.read_bytes() != b"late": wrong += 1; print("WRONG content of", seen)
time.sleep(1)
if {q.name for q in day.iterdir()} != {f"late{n}" for n in range(20)}: wrong += 1; print("WRONG names", sorted(os.listdir(day)))
print("files that appear behind the mount are seen after", slow, flush=True)

def show(e): return "ok" if e is None else f"{type(e).__name__} {e.errno}" if isinstance(e, OSError) else repr(e)
def state(p):
    try: return p.read_bytes()[:12] if p.is_file() else "folder" if p.is_dir() else None
    except FileNotFoundError: return None
    except OSError as e: return show(e)

def trial(name, warm, prepare, act, done, undone, late=lambda: None):
    """done and undone say what the disk holds if the operation was made or not made."""
    global service, wrong
    for p in day.iterdir():
        p.rmdir() if p.is_dir() else p.unlink()
    prepare(); time.sleep(1)
    if warm: os.listdir(day); [os.stat(p) for p in day.iterdir()]
    else: time.sleep(4)
    service.kill(); service.wait(); time.sleep(0.05)
    late()
    code = "import os,sys,time\nb=time.time()\ntry:\n " + act + "\n e=0\nexcept OSError as x: e=x.errno\nprint(e, round(time.time()-b,1))"
    p = subprocess.Popen([sys.executable, "-c", code], cwd="/", env={**os.environ, "D": str(day)}, stdout=subprocess.PIPE, text=True)
    time.sleep(AWAY)
    service = serve()
    try: said = p.communicate(timeout=150)[0].split()
    except subprocess.TimeoutExpired: p.kill(); said = ["hangs", "150"]
    time.sleep(2)
    disk, seen = {q.name: state(q) for q in sorted(real.iterdir())}, None
    try: seen = {n: state(day / n) for n in sorted(os.listdir(day))}
    except OSError as e: seen = show(e)
    truth = "made" if disk == done else "not made" if disk == undone else f"NEITHER {disk}"
    verdict = "fine"
    if said[0] == "0" and disk != done: verdict = "WRONG: told it worked"
    elif said[0] != "0" and disk == done: verdict = "told it failed, but made"
    if disk != seen: verdict += f"; WRONG: the mount shows {seen}"
    wrong += "WRONG" in verdict or "NEITHER" in truth
    print(f"{name:26}{'warm' if warm else 'cold'}  answer {os.strerror(int(said[0])) if said[0].isdigit() and said[0] != '0' else said[0]:34} after {said[1]:>5} s  {truth:9} {verdict}", flush=True)

A, B, N = b"first file\n", b"second one\n", None
def write(n, data): (day / n).write_bytes(data)
D = "os.environ['D']"
two = lambda: (write("a", A), write("b", B))
both = {"a": A, "b": B}
for warm in (True, False):
    trial("delete", warm, two, f"os.unlink({D}+'/a')", {"b": B}, both)
    trial("rename", warm, two, f"os.rename({D}+'/a',{D}+'/c')", {"b": B, "c": A}, both)
    trial("replace", warm, two, f"os.replace({D}+'/a',{D}+'/b')", {"b": A}, both)
    trial("truncate", warm, two, f"os.truncate({D}+'/a',5)", {"a": A[:5], "b": B}, both)
    trial("append", warm, two, f"f=os.open({D}+'/a',os.O_WRONLY|os.O_APPEND);os.write(f,b'x');os.close(f)", {"a": A + b"x", "b": B}, both)
    trial("make a folder", warm, two, f"os.mkdir({D}+'/d')", {**both, "d": "folder"}, both)
    trial("delete a folder", warm, lambda: (two(), (day / "d").mkdir()), f"os.rmdir({D}+'/d')", both, {**both, "d": "folder"})
    trial("new file", warm, two, f"f=os.open({D}+'/n',os.O_WRONLY|os.O_CREAT|os.O_EXCL);os.write(f,b'n');os.close(f)", {**both, "n": b"n"}, both)
    trial("read", warm, two, f"assert os.read(os.open({D}+'/a',os.O_RDONLY),99)==b'first file\\n'", both, both)
# Files that nobody has seen through the mount: they appear while the service is away.
unseen = lambda n: lambda: ((real / f"u{n}").write_bytes(A), (real / f"v{n}").mkdir())
new = lambda n: {**both, f"u{n}": A, f"v{n}": "folder"}
less = lambda d, *names: {k: v for k, v in d.items() if k not in names}
trial("delete unseen", True, two, f"os.unlink({D}+'/u1')", less(new(1), "u1"), new(1), unseen(1))
trial("delete unseen folder", True, two, f"os.rmdir({D}+'/v2')", less(new(2), "v2"), new(2), unseen(2))
trial("replace by unseen", True, two, f"os.replace({D}+'/u3',{D}+'/a')", less(new(3), "u3"), new(3), unseen(3))
trial("read unseen", True, two, f"os.read(os.open({D}+'/u4',os.O_RDONLY),99)", new(4), new(4), unseen(4))
print(f"RESULT away: {wrong} wrong")
service.kill()
sys.exit(wrong != 0)
