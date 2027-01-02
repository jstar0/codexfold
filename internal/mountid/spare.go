package mountid

import "strings"

// SpareSocketName is the socket of the spare way to mount on macOS, for when the
// file system extension cannot be started. It is next to the socket of the service.
const SpareSocketName = "spare.sock"

// SpareSource is what the system calls the source of a spare mount.
func SpareSource(socketPath string) string { return "<" + socketPath + ">:/" }

// IsSpare tells from the mount table whether a mount is a spare one.
func IsSpare(filesystem, source string) bool {
	return strings.EqualFold(filesystem, "nfs") && strings.HasPrefix(source, "</") && strings.HasSuffix(source, "/"+SpareSocketName+">:/")
}
