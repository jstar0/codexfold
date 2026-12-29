"""Only on the test machine: the service also notes which file a change was for."""
import sys
p = sys.argv[1] + "/internal/mountfs/native_fskit_server.go"
s = open(p).read()
def sub(a, b):
    global s
    assert s.count(a) == 1, (s.count(a), a)
    s = s.replace(a, b)
sub("		return nil, int32(c.server.filesystem.TruncatePath(name, size))\n",
    '		errno = c.server.filesystem.TruncatePath(name, size)\n		c.server.record(fmt.Sprintf("path_truncate name=%q size=%d errno=%d", name, size, errno))\n		return nil, int32(errno)\n')
sub("			errno = c.server.filesystem.Unlink(name)\n",
    '			c.server.record(fmt.Sprintf("path_unlink name=%q", name))\n			errno = c.server.filesystem.Unlink(name)\n			c.server.record(fmt.Sprintf("path_unlink name=%q errno=%d", name, errno))\n')
sub("		errno = c.server.filesystem.Rename(oldName, newName)\n",
    '		errno = c.server.filesystem.Rename(oldName, newName)\n		c.server.record(fmt.Sprintf("path_rename new=%q errno=%d", newName, errno))\n')
sub('		c.server.record(fmt.Sprintf("write_result handle=%d reported=%d", handle, n))\n',
    '		c.server.record(fmt.Sprintf("write_result handle=%d reported=%d name=%q", handle, n, handleState.path))\n')
open(p, "w").write(s)

p = sys.argv[1] + "/internal/cli/fs_profile_unix.go"
s = open(p).read()
sub("WriteTo(file, 0)", "WriteTo(file, 2)")
open(p, "w").write(s)

# The extension notes what it was asked for and what it answered.
p = sys.argv[1] + "/platform/darwin/fskit/Extension/ProfileModule.swift"
s = open(p).read()
sub("        try client.remove(join(directory.entry.path, nameString), directory: removedEntry.type == .directory)\n",
    """        let asked = join(directory.entry.path, nameString)
        logger.notice("NOTE remove \\(asked, privacy: .public) begins")
        do { try client.remove(asked, directory: removedEntry.type == .directory) } catch {
            logger.notice("NOTE remove \\(asked, privacy: .public) fails \\(String(describing: error), privacy: .public)")
            throw error
        }
        logger.notice("NOTE remove \\(asked, privacy: .public) done")
""")
sub("        try client.rename(sourcePath, destinationPath, nodeID: item.entry.nodeID)\n",
    """        logger.notice("NOTE rename to \\(destinationPath, privacy: .public) begins")
        do { try client.rename(sourcePath, destinationPath, nodeID: item.entry.nodeID) } catch {
            logger.notice("NOTE rename to \\(destinationPath, privacy: .public) fails \\(String(describing: error), privacy: .public)")
            throw error
        }
        logger.notice("NOTE rename to \\(destinationPath, privacy: .public) done")
""")
sub("""            logger.notice("getAttributes during backend recovery""", """            logger.notice("NOTE getAttributes during backend recovery""")
open(p, "w").write(s)
p = sys.argv[1] + "/platform/darwin/fskit/Extension/Wire.swift"
s = open(p).read()
sub("                guard isWireTransportError(error) else { throw error }\n                // The service is there and still at it.",
    "                changeLog.notice(\"NOTE change sent=\\(requests) error=\\(String(describing: error), privacy: .public)\")\n                guard isWireTransportError(error) else { throw error }\n                // The service is there and still at it.")
sub("import Foundation\n", "import Foundation\nimport os\nprivate let changeLog = Logger(subsystem: \"vip.jstar.codexfold.fskitprofileprobe.module\", category: \"notes\")\n")
open(p, "w").write(s)
