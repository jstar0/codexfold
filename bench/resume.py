"""resume: does the real Codex go on with sessions that it has compressed itself?
First in an ordinary folder, then on the mount, once with the compressed file
as it is and once folded."""
import ctypes, os, shutil, subprocess, sys, time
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
    done = subprocess.run(["codex", "exec", *arguments, "--skip-git-repo-check", words], cwd=project, stdin=subprocess.DEVNULL,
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
for name in ("one", "two"): (day / name).write_text(name)
def answer(call):
    ctypes.set_errno(0); code = call(); return "done" if code == 0 else os.strerror(ctypes.get_errno())
print("RESULT link to a new name:", answer(lambda: libc.link(os.fsencode(day / "one"), os.fsencode(day / "three"))))
print("RESULT link over a file:", answer(lambda: libc.link(os.fsencode(day / "one"), os.fsencode(day / "two"))), (day / "two").read_text())
print("RESULT rename that must not overwrite, to a new name:", answer(lambda: libc.renamex_np(os.fsencode(day / "one"), os.fsencode(day / "four"), 4)))
print("RESULT rename that must not overwrite, over a file:", answer(lambda: libc.renamex_np(os.fsencode(day / "one"), os.fsencode(day / "two"), 4)), (day / "two").read_text())
for name in ("one", "two", "three", "four"): (day / name).unlink(missing_ok=True)

go_on("on the mount, compressed before CodexFold", home, *first, "said before CodexFold")
second = compressed(home, "said on the mount")
for _ in range(60):
    if any(second[0].name in p.read_text(errors="replace") for p in (work / "store/fs/sessions").glob("*/state.json")): break
    time.sleep(1)
else: print("not folded within a minute")
go_on("on the mount, folded", home, *second, "said on the mount")
model.terminate()
print("--- the service"); print((work.parent / "serve.log").read_text(errors="replace")[-1500:])
sys.exit(bool(bad))
