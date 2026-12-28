"""Turn everything back while originals are still being dropped, on a Mac: no service manager.

back_mac.py CODEXFOLD LABEL ROUNDS FILES DELETE RESOURCE
In every second round the files are turned back while their originals are still being dropped."""
import json, os, random, re, subprocess, sys, tempfile, threading, time
from pathlib import Path

program, label, rounds, new, delete, resource = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4]), int(sys.argv[5]), Path(sys.argv[6])
home = Path(tempfile.mkdtemp(prefix="cf-", dir=Path.home())) / "codex"
store, os.environ["CODEX_HOME"] = home / "fold-store", str(home)
for d in ("sessions", "archived_sessions", "fold-fs", "fold-native"): (home / d).mkdir(parents=True)
resource.mkdir(parents=True, exist_ok=True)
rng, expected, made = random.Random(7), {}, 0


def run(*args, check=True):
    done = subprocess.run([program, *args], text=True, capture_output=True, errors="replace")
    if check and done.returncode:
        print(Path("serve.log").read_text(errors="replace")[-6000:])
        sys.exit(f"{args}: {done.returncode}\n{done.stdout[-1500:]}{done.stderr[-1500:]}")
    return done


def count(pattern):
    return sum(1 for _ in (store / "fs").glob(pattern))


def waiting():
    return sum((store / "fs/sessions" / p.stem).is_dir() for p in (store / "fs/deletions").glob("*.json"))


def readable(path):
    try: return path.read_bytes() == expected[path]
    except OSError: return False


def wait(what, check, limit):
    end = time.time() + limit
    while not check():
        if time.time() > end:
            print(Path("serve.log").read_text(errors="replace")[-6000:])
            sys.exit(f"RESULT {label}: {what} NOT within {limit} s")
        time.sleep(0.2)


log = open("serve.log", "ab", buffering=0)
service = subprocess.Popen([program, "fs", "serve", "--apply", "--canonical-namespace", "--frontend", "native-fskit", "--codex-home", str(home), "--store", str(store), "--mount", str(home / "fold-fs"),
                            "--native-root", str(home / "fold-native"), "--fskit-resource", str(resource), "--enrollment-interval", "2s", "--enrollment-stable-for", "1s"], stdout=log, stderr=log)
wait("the service", lambda: (resource / "daemon.sock").exists(), 40)
print(subprocess.run(["mount", "-F", "-t", "codexfoldnative", str(resource), str(home / "fold-fs")], capture_output=True, text=True, timeout=60))
place = ["--codex-home", str(home), "--mount", str(home / "fold-fs"), "--native-root", str(home / "fold-native")]
run("fs", "namespace", "activate", *place, "--apply")
stuck, wrong = set(), 0
alive = lambda: count("sessions/*/state.json") - waiting()
for n in range(rounds):
    while len(expected) < new + delete:
        path = home / "sessions/2026" / f"{1 + made % 12:02}" / f"rollout-{made:05}.jsonl"
        path.parent.mkdir(parents=True, exist_ok=True)
        expected[path] = "".join(json.dumps({"n": made, "line": i, "text": f"{rng.getrandbits(400):x} the same words again and again"}) + "\n" for i in range(rng.randint(20, 300))).encode()
        path.write_bytes(expected[path]); made += 1
    early = n % 2 == 1
    wait("everything folded", lambda: alive() >= len(expected) and (early or count("snapshots/*/native.jsonl") == 0), 400)
    originals = count("snapshots/*/native.jsonl")
    for path in list(expected)[:delete]:
        path.unlink(); del expected[path]
    begin, done, back = time.time(), [], None
    worker = threading.Thread(target=lambda: done.append(run("fs", "restore-all", "--apply", *place, check=False)))
    worker.start()
    while worker.is_alive():
        if back is None and alive() <= 0: back = time.time() - begin
        time.sleep(0.2)
    took = time.time() - begin
    stuck |= set(re.findall(r"retirement (file-\w+): acknowledged retirement managed checkpoint changed", Path("serve.log").read_text(errors="replace")))
    wrong += sum(not readable(p) for p in expected)
    print(f"RESULT {label}: round {n + 1}, {len(expected)} files, {delete} deleted, {originals} originals left: all back after {back or -1:.0f} s, restore-all {done[0].returncode} after {took:.0f} s; stuck so far {len(stuck)}, wrong so far {wrong} {(done[0].stdout + done[0].stderr).strip().splitlines()[-1:]}", flush=True)
    if done[0].returncode:
        print(Path("serve.log").read_text(errors="replace")[-6000:]); break
    run("fs", "restore-all", *place, "--cancel")
print("deactivate", run("fs", "restore-all", "--apply", *place, check=False).returncode, run("fs", "namespace", "deactivate", *place, "--apply", check=False).returncode)
print(f"RESULT {label}: as ordinary folders {sum(not readable(p) for p in expected)} wrong of {len(expected)}", flush=True)
service.terminate()
subprocess.run(["umount", str(home / "fold-fs")])
