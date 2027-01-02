"""Bench only: let the service write how long each replaced file took and how much of it was processor time."""
from pathlib import Path
p = Path("internal/cli/fs_namespace_retirement.go")
s = p.read_text(encoding="utf8")
old = """						return prepareNamespaceReplacement(ctx, store, source, id)
"""
new = """						runtime.LockOSThread()
						defer runtime.UnlockOSThread()
						began, busy := time.Now(), benchThreadTime()
						session, closer, err := prepareNamespaceReplacement(ctx, store, source, id)
						fmt.Fprintf(os.Stderr, "TIMING ok=%t ms=%d cpu_ms=%d\\n", err == nil, time.Since(began).Milliseconds(), (benchThreadTime() - busy).Milliseconds())
						return session, closer, err
"""
assert s.count(old) == 1
s = s.replace(old, new)
old = "filesystem.SetReplacementFoldPacing(restAfterWork, "
assert s.count(old) == 1
s = s.replace(old, """filesystem.SetReplacementFoldPacing(func(ctx context.Context, worked time.Duration) {
		fmt.Fprintf(os.Stderr, "WHOLE ms=%d\\n", worked.Milliseconds())
		restAfterWork(ctx, worked)
	}, """)
s = s.replace('	"io"\n', '	"io"\n	"os"\n	"runtime"\n', 1)
p.write_text(s, encoding="utf8", newline="\n")
Path("internal/cli/bench_windows.go").write_text("""package cli

import (
	"time"

	"golang.org/x/sys/windows"
)

func benchThreadTime() time.Duration {
	var created, exited, kernel, user windows.Filetime
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetThreadTimes")
	proc.Call(uintptr(windows.CurrentThread()), ptr(&created), ptr(&exited), ptr(&kernel), ptr(&user))
	sum := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration(sum(kernel)+sum(user)) * 100
}
""".replace('	"time"\n', '	"time"\n	"unsafe"\n') + """
func ptr(f *windows.Filetime) uintptr { return uintptr(unsafe.Pointer(f)) }
""", encoding="utf8")
Path("internal/cli/bench_linux.go").write_text("""package cli

import (
	"time"

	"golang.org/x/sys/unix"
)

func benchThreadTime() time.Duration {
	var usage unix.Rusage
	_ = unix.Getrusage(unix.RUSAGE_THREAD, &usage)
	return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
}
""", encoding="utf8")

p = Path("internal/cli/fs.go")
s = p.read_text(encoding="utf8")
old = "	purged, err := vfs.AdvanceSessionDeletion(store, deletion)\n"
assert s.count(old) == 1
s = s.replace(old, """		runtime.LockOSThread()
		began, busy, written, noted := time.Now(), benchThreadTime(), vfs.BenchPurgeWrites.Load(), vfs.BenchPurgeNotes.Load()
		purged, err := vfs.AdvanceSessionDeletion(store, deletion)
		fmt.Fprintf(os.Stderr, "PURGE id=%s purged=%t ms=%d cpu_ms=%d writes=%d notes_us=%d\\n", deletion.SessionID, purged, time.Since(began).Milliseconds(), (benchThreadTime() - busy).Milliseconds(), vfs.BenchPurgeWrites.Load()-written, (vfs.BenchPurgeNotes.Load()-noted)/1000)
		runtime.UnlockOSThread()
""")
old = "				observation.CleanupError = cleanupErr\n"
assert s.count(old) == 1
s = s.replace(old, old + """				if deletionReplay.Replayed != 0 {
					fmt.Fprintf(os.Stderr, "CLEARED sessions=%d ms=%d\\n", deletionReplay.Replayed, time.Since(clearing.started).Milliseconds())
				}
""")
p.write_text(s, encoding="utf8", newline="\n")
p = Path("internal/vfs/session_deletion_purge.go")
s = p.read_text(encoding="utf8")
old = "func commitSessionDeletionPurge(root string, receipt SessionDeletionPurge, replace bool) error {\n"
assert s.count(old) == 1
s = s.replace(old, "var BenchPurgeWrites, BenchPurgeNotes atomic.Int64\n\n" + old + "	BenchPurgeWrites.Add(1)\n	defer func(began time.Time) { BenchPurgeNotes.Add(int64(time.Since(began))) }(time.Now())\n").replace('	"strings"\n', '	"strings"\n	"sync/atomic"\n', 1)
p.write_text(s, encoding="utf8", newline="\n")

# CPU profiles: of the service between two files the test makes, of each child over its whole life.
p = Path("cmd/codexfold/main.go")
s = p.read_text(encoding="utf8")
old = "	command := cli.NewRootCommand()\n"
assert s.count(old) == 1
s = s.replace(old, "	finished := benchProfile()\n" + old)
old = "	if err := command.Execute(); err != nil {\n"
assert s.count(old) == 1
s = s.replace(old, "	err = command.Execute()\n	finished()\n	if err != nil {\n")
p.write_text(s, encoding="utf8", newline="\n")
Path("cmd/codexfold/bench.go").write_text("""package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime/pprof"
	"strings"
	"time"
)

func benchProfile() func() {
	dir := os.Getenv("CODEXFOLD_BENCH")
	if dir == "" {
		return func() {}
	}
	began := time.Now()
	name := filepath.Join(dir, fmt.Sprintf("child-%d-%d", os.Getpid(), began.UnixNano()))
	if len(os.Args) > 2 && os.Args[2] == "serve" {
		go func() {
			wait := func(what string) {
				for {
					if _, err := os.Stat(filepath.Join(dir, what)); err == nil {
						return
					}
					time.Sleep(time.Second)
				}
			}
			wait("start")
			file, err := os.OpenFile(filepath.Join(dir, "service.pprof"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				return // the service was started again after the measurement
			}
			if err := pprof.StartCPUProfile(file); err != nil {
				panic(err)
			}
			wait("stop")
			pprof.StopCPUProfile()
			file.Close()
			os.Create(filepath.Join(dir, "written"))
		}()
		return func() {}
	}
	file, err := os.Create(name + ".pprof")
	if err != nil {
		panic(err)
	}
	_ = pprof.StartCPUProfile(file)
	return func() {
		pprof.StopCPUProfile()
		file.Close()
		_ = os.WriteFile(name+".txt", []byte(fmt.Sprintf("%d %d %s", began.UnixMilli(), time.Since(began).Milliseconds(), strings.Join(os.Args[1:3], " "))), 0o600)
	}
}
""", encoding="utf8", newline="\n")
