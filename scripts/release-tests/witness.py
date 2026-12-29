"""Only used on the throwaway synthetic mount after the health check failed."""
import fcntl
import os
from pathlib import Path
import sys

if sys.platform != "darwin" or os.environ.get("RUNNER_ENVIRONMENT") != "github-hosted":
    raise SystemExit("hosted Mac required")
home = Path(sys.argv[1]).resolve(strict=True)
assert home == Path(os.environ["CODEX_HOME"]).resolve(strict=True) and home.name.startswith("fold-release-")
health = home / "fold-fs" / ".codexfold-health"
print("WITNESS health before", health.read_bytes())
with health.open("rb", buffering=0) as f:
    try:
        fcntl.fcntl(f, fcntl.F_NOCACHE, 1)
        print("WITNESS health F_NOCACHE", f.read())
    except (AttributeError, OSError) as err:
        print("WITNESS F_NOCACHE unavailable", repr(err))

leaf = f"after-restart-{sys.argv[2]}.bin"
name = home / "sessions" / leaf
expected = os.urandom(613)
with name.open("xb", buffering=0) as f:
    assert f.write(expected) == len(expected)
    os.fsync(f.fileno())
for root in [home / "fold-native", home / "fold-fs", home]:
    check = root / "sessions" / leaf
    got = check.read_bytes()
    print("WITNESS", root.name, len(got), "equal", got == expected)
    assert got == expected, "unexpected contents of fresh file"
print("WITNESS health after", health.read_bytes())
