"""Guest side: made-up sessions in the ordinary ~/.codex, and whether they are still right."""
import hashlib, json, os, random, subprocess, sys, time
from pathlib import Path
home = Path.home() / ".codex"
copy = Path.home() / "expected.json"
roots = ("sessions", "archived_sessions")
command = sys.argv[1]


def content(seed):
    rng = random.Random(seed)
    words = [rng.randbytes(40).hex() for _ in range(60)]
    return "".join(json.dumps({"n": i, "text": rng.choice(words) * 3}) + "\n" for i in range(rng.randint(50, 900))).encode()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def found():
    return {str(Path(at, name).relative_to(home)): Path(at, name) for root in roots for at, _, names in os.walk(str(home / root) + "/") for name in names}


def check():
    expected = json.loads(copy.read_text())
    files = found()
    if set(files) != set(expected):
        raise AssertionError(f"names differ {sorted(set(files) ^ set(expected))[:5]}")
    for name, path in files.items():
        if digest(path.read_bytes()) != expected[name]:
            raise AssertionError(f"differs: {name}")
    return len(files)


def folded():
    return sum(1 for _ in (home / "fold-store/fs/sessions").rglob("state.json"))


if command == "make":
    expected, old = {}, time.time() - 7200
    for i in range(300):
        path = home / roots[i % 4 == 0] / f"2026/01/{i % 9:02}/rollout-{i:04}.jsonl"
        path.parent.mkdir(parents=True, exist_ok=True)
        data = content(i)
        path.write_bytes(data)
        os.utime(path, (old, old))
        expected[str(path.relative_to(home))] = digest(data)
    copy.write_text(json.dumps(expected))
elif command == "folded":
    begin = time.time()
    while folded() < len(json.loads(copy.read_text())):
        if time.time() - begin > 300:
            raise SystemExit(f"only {folded()} folded")
        time.sleep(0.5)
    print(f"RESULT all {folded()} folded after {time.time() - begin:.0f} s")
elif command == "same":
    begin, last = time.time(), None
    while True:
        try:
            number = check()
            break
        except Exception as error:
            if last is None or str(error) != str(last):
                print("not yet:", repr(error)[:200])
            last = error
            if time.time() - begin > 120:
                raise
            time.sleep(0.2)
    up = float(open("/proc/uptime").read().split()[0])
    print(f"RESULT {sys.argv[2]}: {number} files the same, after {time.time() - begin:.1f} s, {up:.0f} s after the start, folded {folded()}, "
          f"link {os.path.islink(home / 'sessions')}")
elif command == "change":
    # Every kind of change to folded files.
    expected = json.loads(copy.read_text())
    for i, (name, path) in enumerate(sorted(found().items())):
        if i % 5 == 0:
            with open(path, "ab") as file:
                file.write(f'{{"appended": {i}}}\n'.encode())
        elif i % 5 == 1:
            with open(path, "r+b") as file:
                file.seek(1000); file.write(b"XYZ")
        elif i % 5 == 2:
            os.truncate(path, 5000)
        else:
            continue
        expected[name] = digest(path.read_bytes())
    with open(copy, "w") as file:
        json.dump(expected, file); file.flush(); os.fsync(file.fileno())
    subprocess.run(["sync"])
elif command == "write":
    # Says each line only when it is on the disk; whoever reads this is outside the machine.
    names = sorted(found())[4 * int(sys.argv[2]):][:4]
    files = [open(home / name, "ab") for name in names]
    number = 0
    while True:
        file = files[number % 4]
        file.write(json.dumps({"confirmed": number, "pad": "p" * 300}).encode() + b"\n"); file.flush(); os.fsync(file.fileno())
        print(number, flush=True)
        number += 1
elif command == "written":
    # After the power cut: everything confirmed is there, nothing is broken, and the rest is unchanged.
    last, names = int(sys.argv[2]), sorted(json.loads(copy.read_text()))[4 * int(sys.argv[3]):][:4]
    expected = json.loads(copy.read_text())
    begin = time.time()
    while True:
        try:
            data = {name: (home / name).read_bytes() for name in names}
            break
        except OSError as error:
            if time.time() - begin > 120: raise
            time.sleep(0.2)
    seen = set()
    for name, content_now in data.items():
        place = content_now.index(b'{"confirmed"')
        assert digest(content_now[:place]) == expected[name], f"what was there changed: {name}"
        assert content_now.endswith(b"\n"), f"the last line is broken: {name}"
        for line in content_now[place:].splitlines():
            seen.add(json.loads(line)["confirmed"])
        expected[name] = digest(content_now)
    missing = set(range(last + 1)) - seen
    assert not missing, f"confirmed and gone: {sorted(missing)[:5]}"
    print(f"RESULT after the power cut all {last + 1} confirmed lines are there, {max(seen) - last} more, read after {time.time() - begin:.1f} s")
    copy.write_text(json.dumps(expected))
    subprocess.run(["sync"])
