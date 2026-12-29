"""Only on the test machine: the extension notes when it still has a file open
that it is asked to delete, and when a deletion fails."""
import sys
path = sys.argv[1] + "/platform/darwin/fskit/Extension/ProfileModule.swift"
s = open(path).read()
a = "        try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory)\n"
assert s.count(a) == 1
s = s.replace(a, """        let own = item.io()?.handle ?? 0
        if own != 0 { logger.notice("NOTE own handle at \\(nameString, privacy: .public)") }
        do { try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory) } catch {
            logger.notice("NOTE remove fails \\(nameString, privacy: .public) own handle \\(own) \\(String(describing: error), privacy: .public)")
            throw error
        }
""")
open(path, "w").write(s)
