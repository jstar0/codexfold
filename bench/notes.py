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
