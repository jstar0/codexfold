"""Add a passive caller check to temporary Go builds of the two commits."""
from pathlib import Path
import re

host = Path("internal/mountfs/host_windows.go")
s = host.read_text()
s = s.replace('\t"path"', '\t"path"\n\t"runtime"\n\t"strconv"')
s = s.replace("type windowsHost struct {", """var probeParent, _ = strconv.Atoi(os.Getenv("SYNTHETIC_PARENT"))
var probeService = os.Getpid()
var probeSeen, probeSelf sync.Map
var probeStack sync.Once

func reportCaller(action, name string) {
    _, _, caller := fuse.Getcontext()
    if caller == probeParent {
        if _, seen := probeSeen.LoadOrStore(action, true); !seen {
            fmt.Fprintf(os.Stderr, "CONFIRMED caller=%d operation=%s service=%d\\n", caller, action, probeService)
        }
        return
    }
    if caller != probeService {
        return
    }
    if _, seen := probeSelf.LoadOrStore(action+name, true); !seen {
        fmt.Fprintf(os.Stderr, "SELF caller=%d operation=%s file=%q\\n", caller, action, name)
    }
    probeStack.Do(func() {
        buf := make([]byte, 128<<10)
        n := runtime.Stack(buf, true)
        fmt.Fprintf(os.Stderr, "SELF stack begin\\n%s\\nSELF stack end\\n", buf[:n])
    })
}

type windowsHost struct {""")
def add(m):
    op = m.group(1)
    name = m.group(2).split(" ")[0]
    if name == "_":
        name = '""'
    return m.group(0) + '\n\treportCaller("' + op + '", ' + name + ')'

s, count = re.subn(r'^func \(h \*windowsHost\) ([A-Z]\w+)\((.*)\) .* \{$', add, s, flags=re.M)
print("instrumented WinFsp callbacks", count)
assert count == 18, count
host.write_text(s)
