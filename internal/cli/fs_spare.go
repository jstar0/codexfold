package cli

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/nfsmount"
	"github.com/jstar0/codexfold/internal/service"
)

// serveSpareMount answers the spare way to mount, which the supervisor uses when
// the extension cannot be started. Until then nobody connects, and all it has is a
// socket. If it fails, the usual way goes on.
func serveSpareMount(ctx context.Context, filesystem *mountfs.Filesystem, serviceSocket, resource string, identity []byte, activity *mountfs.IOActivityCounter, log io.Writer) {
	if !fskitproto.UsesDirectoryResource(resource) || filepath.Dir(serviceSocket) != filepath.Clean(resource) {
		return // only that folder is closed to others
	}
	record := func(message string) { _, _ = fmt.Fprintf(log, "spare mount: %s\n", message) }
	if err := nfsmount.Serve(ctx, filesystem, nfsmount.Options{
		SocketPath: service.SpareSocketPath(resource),
		NamesPath:  filepath.Join(resource, "spare-names"),
		Identity:   identity, Activity: activity, Recorder: record,
	}); err != nil {
		record(err.Error())
	}
}
