"""resume: does the real Codex go on with sessions that it has compressed itself?
First in an ordinary folder, then on the mount, once with the compressed file
as it is and once folded."""
import ctypes, os, shutil, sqlite3, subprocess, sys, time
from pathlib import Path

binary, work, resource = Path(sys.argv[1]), Path(sys.argv[2]), sys.argv[3]
bench = Path(__file__).parent
bad = []

def config(home, address):
    home.mkdir(parents=True, exist_ok=True)
    (home / "config.toml").write_text(f'''model = "test"
model_provider = "local"
check_for_update_on_startup = false
[analytics]
enabled = false
[model_providers.local]
name = "local"
base_url = "http://{address}/v1"
wire_api = "responses"
''')

def codex(home, *arguments, words):
    done = subprocess.run(["codex", "exec", *arguments, "--skip-git-repo-check", "-"], cwd=project, input=words,
                          env={**os.environ, "CODEX_HOME": str(home)}, capture_output=True, text=True, timeout=120)
    return done.returncode, (done.stdout + done.stderr)[-900:]

def rollouts(home): return {p for p in (home / "sessions/").rglob("*") if p.is_file() or p.is_symlink()}
def names(home): return sorted(p.name for p in rollouts(home))

def compressed(home, words):
    before = rollouts(home)
    code, log = codex(home, words=words)
    plain = [p for p in rollouts(home) - before if p.name.endswith(".jsonl")]
    if code or len(plain) != 1: print("no session", code, plain, log); sys.exit(1)
    plain = plain[0]; data = plain.read_bytes(); stat = plain.stat()
    subprocess.run(["zstd", "-q", "-3", str(plain), "-o", f"{plain}.zst"], check=True)
    os.utime(f"{plain}.zst", (stat.st_atime, stat.st_mtime)); plain.unlink()
    return plain, data

def go_on(what, home, plain, data, words):
    session = plain.stem[-36:]
    code, log = codex(home, "resume", session, words="and now again")
    last = requests.read_text().splitlines()[-1]
    now = plain.read_bytes() if plain.exists() else None
    fine = code == 0 and words in last and now is not None and now.startswith(data) and len(now) > len(data)
    print(f"RESULT {what}: {'goes on' if fine else 'FAILED'}, exit {code}, remembers {words in last}, "
          f"plain file {None if now is None else len(now)} (was {len(data)}), files {names(home)}", flush=True)
    if not fine: bad.append(what); print(log)

project = work / "project"; project.mkdir()
requests = work / "requests"
subprocess.run(["go", "build", "-o", str(work / "model"), str(bench / "model.go")], check=True)
model = subprocess.Popen([str(work / "model"), str(work / "address"), str(requests)])
while not (work / "address").exists(): time.sleep(0.1)
address = (work / "address").read_text()
print(subprocess.run(["codex", "--version"], capture_output=True, text=True).stdout.strip())

plainhome = work / "plain"; config(plainhome, address)
go_on("an ordinary folder", plainhome, *compressed(plainhome, "said on an ordinary disk"), "said on an ordinary disk")

home = work / "home"; config(home, address)
first = compressed(home, "said before CodexFold")
done = subprocess.run([str(binary), "fs", "namespace", "activate", "--codex-home", home, "--mount", work / "mount", "--native-root", work / "native", "--apply"], capture_output=True, text=True)
print("activate", done.returncode, (done.stdout + done.stderr)[-400:])

libc = ctypes.CDLL(None, use_errno=True)
day = first[0].parent
def answer(call):
    ctypes.set_errno(0); code = call(); return "done" if code == 0 else os.strerror(ctypes.get_errno())
for name in ("one", "two", "five"): (day / name).write_text(name)
link = lambda a, b: answer(lambda: libc.link(os.fsencode(day / a), os.fsencode(day / b)))
move = lambda a, b: answer(lambda: libc.renamex_np(os.fsencode(day / a), os.fsencode(day / b), 4))
print("RESULT link to a new name:", link("one", "three"))
print("RESULT link over a file:", link("one", "two"), (day / "two").read_text())
said = move("one", "two"); kept = (day / "two").read_text()
print("RESULT rename that must not overwrite, over a file:", said, "- it still holds", kept)
if kept != "two" or said == "done": bad.append("a rename that must not overwrite did")
said = move("one", "four"); print("RESULT rename that must not overwrite, to a new name:", said, sorted(p.name for p in day.iterdir() if len(p.name) < 6))
# Somebody else makes the file in the moment between: many tries at once.
import threading
both = 0
for n in range(200):
    a, b, target = day / f"a{n}", day / f"b{n}", day / f"t{n}"
    a.write_text("a"); b.write_text("b"); said = {}
    go = threading.Barrier(2)
    def one(name):
        go.wait(); said[name] = move(f"{name}{n}", f"t{n}")
    pair = [threading.Thread(target=one, args=(x,)) for x in "ab"]
    for t in pair: t.start()
    for t in pair: t.join()
    won = [x for x in "ab" if said[x] == "done"]
    if len(won) != 1 or target.read_text() != won[0]: both += 1; print("   ", n, said, target.read_text() if target.exists() else None)
    for p in (a, b, target): p.unlink(missing_ok=True)
print(f"RESULT two such renames to one name at the same time: {both} of 200 wrong"); 
if both: bad.append("two renames both won")
for name in ("one", "two", "three", "four", "five"): (day / name).unlink(missing_ok=True)

go_on("on the mount, compressed before CodexFold", home, *first, "said before CodexFold")

def pack(what, home, folded):
    """An old session, and Codex told to pack old sessions."""
    before = rollouts(home)
    code, log = codex(home, words="said long ago")
    plain = [p for p in rollouts(home) - before if p.name.endswith(".jsonl")][0]
    data = plain.read_bytes()
    if folded:
        for _ in range(60):
            if not (work / "native" / plain.relative_to(home)).exists(): break
            time.sleep(1)
        else: print("not folded within a minute")
    old = time.time() - 10 * 86400; os.utime(plain, (old, old))
    code, log = codex(home, "-c", "features.local_thread_store_compression=true", words="something else")
    packed = Path(f"{plain}.zst"); now = None
    if packed.exists(): now = subprocess.run(["zstd", "-dqc", str(packed)], capture_output=True).stdout
    fine = now == data and not plain.exists()
    print(f"RESULT {what}, Codex packs an old session: {'done' if fine else 'NOT DONE'}, packed {now is not None}, same {now == data}, plain file there {plain.exists()}", flush=True)
    for db in home.glob("logs_*.sqlite"):
        try:
            for row in sqlite3.connect(f"file:{db}?mode=ro", uri=True).execute("select level, feedback_log_body from logs where target like 'codex_rollout%' and level in ('WARN','ERROR','INFO') order by id desc limit 6"): print("   ", str(row)[:300])
        except sqlite3.Error as error: print("   ", error)
    if not fine: bad.append(what + ", packing"); print(log)
    elif packed.exists(): go_on(what + ", packed by Codex", home, plain, data, "said long ago")

# CodexFold stores a packed file itself once it has been left alone for a while.
import base64
# It does so only when the store holds most of the content: here because of a
# second session in which the same was said.
blob = "said on the mount " + base64.b64encode(os.urandom(600_000)).decode()
before = rollouts(home); codex(home, words=blob)
twin = [p for p in rollouts(home) - before if p.name.endswith(".jsonl")][0]
for _ in range(90):
    if not (work / "native" / twin.relative_to(home)).exists(): break
    time.sleep(1)
else: print("the session with the same content was not folded")
# Codex has to pack it: only its own bytes can be given back exactly.
before = rollouts(home); codex(home, words=blob)
plain = [p for p in rollouts(home) - before if p.name.endswith(".jsonl")][0]
second = plain, plain.read_bytes()
old = time.time() - 10 * 86400; os.utime(plain, (old, old))
for marker in home.rglob("rollout-compression.lock"): marker.unlink() # it packs once in six hours
codex(home, "-c", "features.local_thread_store_compression=true", words="something else again")
print("packed size", Path(f"{second[0]}.zst").stat().st_size)
native = work / "native" / second[0].relative_to(home).with_name(second[0].name + ".zst")
packed = Path(f"{second[0]}.zst")
def service_log():
    print("--- the service"); print((work.parent / "serve.log").read_text(errors="replace")[-6000:], flush=True)
began, state, stored = time.time(), None, 0
while time.time() < (stored or began) + 900:
    # Only behind the mount: a look through it is work that the service gives way to.
    now = dict(native=native.exists(), plain_native=(work / "native" / second[0].relative_to(home)).exists(),
               sessions=len(list((work / "store").glob("fs/sessions/*/state.json"))), originals=len(list((work / "store").glob("fs/snapshots/*/native.jsonl"))),
               deletions=len(list((work / "store").glob("fs/deletions/*.json"))), manifests=len(list((work / "store").glob("manifests/**/*.json"))))
    if now != state: print(f"{time.strftime('%H:%M:%S', time.gmtime())} {time.time() - began:.0f} s: {now}", flush=True); state = now
    if not now["native"]:
        print("RESULT the packed file left the ordinary folder", flush=True)
        for root, _, files in os.walk(work / "native"): print("  ", root[-40:], files)
        service_log(); print("   on the mount", names(home), "packed", packed.exists(), "plain", second[0].exists())
        for file in sorted((work / "store/fs").rglob("*.json"))[:60]: print("  ", str(file)[-110:], file.stat().st_size)
        for file in sorted((work / "store").glob("fs/**/namespace*.json"))[:2]: print(file.read_text()[-3000:])
        time.sleep(5); service_log(); sys.exit(1)
    if not stored and subprocess.run(["xattr", "-p", "user.codexfold.native-zst", str(native)], capture_output=True).returncode == 0:
        stored = time.time(); print("stored after", round(stored - began), "s", flush=True)
    # Ordinary folding looks every 2 seconds here, and must leave it alone.
    if stored and time.time() > stored + 90: print("still there 90 seconds later", flush=True); break
    time.sleep(2)
else: print("RESULT the packed file was not stored in 15 minutes"); bad.append("not stored"); service_log()
print("RESULT the stored file: allocated", native.stat().st_blocks * 512, "of", packed.stat().st_size, "bytes, unpacks to the same:",
      subprocess.run(["zstd", "-dqc", str(packed)], capture_output=True).stdout == second[1])
go_on("on the mount, packed file stored by CodexFold", home, *second, "said on the mount")
model.terminate()
print("--- the service"); print((work.parent / "serve.log").read_text(errors="replace")[-1500:])
sys.exit(bool(bad))
