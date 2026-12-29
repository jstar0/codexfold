"""Only on the test machine: who still has a file open when it is deleted?
With `old` the extension deletes first and closes afterwards, as before."""
import sys
root, old = sys.argv[1], sys.argv[2:] == ["old"]
def change(path, pairs):
    s = open(path).read()
    for a, b in pairs:
        assert s.count(a) == 1, (s.count(a), a)
        s = s.replace(a, b)
    open(path, "w").write(s)
change(root + "/internal/mountfs/filesystem.go", [("	busy := f.nameInUseLocked(cleaned)\n", """	busy := f.nameInUseLocked(cleaned)
	if busy {
		for id, handle := range f.handles {
			if handle.path != cleaned {
				continue
			}
			go func(since time.Time) {
				open := true
				for open && time.Since(since) < 5*time.Second {
					time.Sleep(200 * time.Microsecond)
					f.mu.RLock()
					_, open = f.handles[id]
					f.mu.RUnlock()
				}
				fmt.Fprintf(os.Stderr, "BUSY handle=%d %s closed %v later, still open %t\\n", id, cleaned, time.Since(since).Round(100*time.Microsecond), open)
			}(time.Now())
		}
	}
""")])
swift = root + "/platform/darwin/fskit/Extension/ProfileModule.swift"
first = "        // it again.\n        closeIO(item.replaceIO(nil))\n        try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory)\n"
note = """        let own = item.io()
        if let own { logger.notice("NOTE own handle=\\(own.handle) opened by \\(own.note, privacy: .public) last close \\(item.note, privacy: .public)") }
"""
fails = """        do { try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory) } catch {
            let now = item.io()
            logger.notice("NOTE remove fails \\(nameString, privacy: .public) own handle before=\\(own?.handle ?? 0) now=\\(now?.handle ?? 0) \\(now?.note ?? "", privacy: .public) last close \\(item.note, privacy: .public)")
            throw error
        }
"""
change(swift, [
    (first, "        // it again.\n" + note + ("" if old else "        closeIO(item.replaceIO(nil))\n") + fails),
    ("    let clientEpoch: UInt64\n    private let foregroundFetchLock", "    let clientEpoch: UInt64\n    var note = \"\"\n    private let foregroundFetchLock"),
    ("    private(set) var deleted = false\n\n    init(entry: WireEntry) {", "    private(set) var deleted = false\n    var note = \"never\"\n\n    init(entry: WireEntry) {"),
    ("        noLaterThan deadline: AwakeDeadline? = nil\n    ) throws -> CodexFoldIO {\n        if let existing = item.io() {", "        noLaterThan deadline: AwakeDeadline? = nil,\n        from caller: String = #function\n    ) throws -> CodexFoldIO {\n        if let existing = item.io() {"),
    ("        let installed = item.installIO(io, requiresWritable: writable)\n", "        io.note = \"\\(caller) writable=\\(writable) at \\(Date().timeIntervalSince1970)\"\n        let installed = item.installIO(io, requiresWritable: writable)\n"),
    ("        let closed = item.replaceIO(nil)\n", "        let closed = item.replaceIO(nil)\n        item.note = \"at \\(Date().timeIntervalSince1970) of handle \\(closed?.handle ?? 0)\"\n"),
])
