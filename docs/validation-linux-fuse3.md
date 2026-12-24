# Linux FUSE3 Validation

## Status

Since December 25, 2026, CI tests the archive a release would ship on every change: on Ubuntu 22.04 and 26.04 (x86-64) and on Ubuntu 24.04 (arm64), as an unprivileged user with a real FUSE3 mount and a real `systemd --user` service. [`scripts/test-install.sh`](../scripts/test-install.sh) does this:

1. Create sessions in an ordinary Codex home, one of them with the real Codex CLI.
2. Install the service and activate the mount.
3. Wait until every file is folded.
4. Append, overwrite and truncate folded files.
5. Kill the service with `SIGKILL` and wait for systemd to bring it back.
6. Unfold everything, stop the service and go back to ordinary folders.

Complete files are compared after each step. Codex continues its session after each step too, and the request it sends has to contain everything said before. A local stand-in answers for the model, so no account or network model is involved.

The adapter suite described below runs on the same three systems.

Not tested on Linux: a machine restart, power loss, a full disk, updating to a newer version, the Codex desktop app and IDE extensions, and distributions other than Ubuntu and Debian. The project therefore remains `fs-engine-preview`.

### libfuse 3.17 and later

Ubuntu 26.04 and Debian 13 ship `libfuse3.so.4`. Its interface is that of 3.10, which the archive is built against, but the FUSE binding looks only for `libfuse3.so.3`. `internal/mountfs/libfuse_linux.c` tries the new name when the old one is missing.

## Managed Deletion Identity Boundary

Purge receipt v3 code on Linux now requires an explicit `linux-statx-btime-fs-ioc-getversion-v1` identity proof for the quarantine root and every recorded entry. While each object remains open through one descriptor, CodexFold obtains `statx(..., AT_EMPTY_PATH, STATX_BASIC_STATS | STATX_BTIME)` and `FS_IOC_GETVERSION`, checks the `statx` device/inode/UID/GID against `fstat`, captures the extended-attribute boundary, and repeats the complete identity capture before authorizing any physical removal. The birth time and nonzero inode generation are bound into the receipt tree hash together with the proof and source identifiers.

This is deliberately not a universal Linux capability claim. A filesystem or kernel that does not provide `STATX_BTIME`, rejects `FS_IOC_GETVERSION`, returns a zero generation, or produces inconsistent identity fields cannot authorize physical purge. CodexFold fails closed: the tombstone and quarantined content remain available for diagnosis or a later retry. `statx.mnt_id`, device/inode alone, UID/GID, file bytes, and content hashes are not accepted as substitutes for inode generation.

The Debian 12 evidence below predates this gate. The purge tests in `internal/vfs` use the real system calls and pass in CI on the ext4 disks of Ubuntu 22.04 and 26.04. Other filesystems, such as Btrfs and XFS, have not been tried.

## Real Adapter Gate

Recorded on Debian 12. The race-enabled FUSE3 suite passed all of the following against disposable roots:

- Exact managed reads, append plus `fsync`, random writes through complete copy-on-write, truncate, clean unmount, and remount.
- Canonical archive and unarchive renames, managed-over-native preference, native fallback, and managed-state removal.
- A separately hosted filesystem process killed with `SIGKILL`, strict detection of the resulting disconnected mount, `fusermount3 -uz` recovery, backing-directory resealing, and a successful replacement mount.
- A `0500` unmounted backing directory before activation and after every normal or crash-recovery shutdown.
- A dependency boundary that keeps `internal/fold` independent of Codex SQLite discovery and keeps `internal/mountfs` independent of `internal/codex`, `internal/service`, and all `modernc.org` packages.

The latest race run measured a 16 MiB sequential managed read at `65.65 MiB/s` and 50 append-plus-`fsync` operations at `1.131011 ms` p95. These exceed the current Linux safety floors of `25 MiB/s` sequential read and `250 ms` append-plus-`fsync` p95. They are adapter gates, not universal hardware claims.

## Real Systemd User Gate

The generated unit passed `systemd-analyze --user verify`. A FUSE3-enabled CodexFold binary then completed this isolated lifecycle through the public CLI:

1. `fs service install --apply` wrote the user unit, enabled it, started it, and returned only after both the process and CodexFold mount identity were healthy.
2. `fs service status` reported `daemon_running=true` and `mount_healthy=true`; the kernel exposed a `fuse` mount with source `codexfold`.
3. A direct `SIGKILL` of the running service process triggered the unit's restart policy. The replacement used a new main PID, recovered the disconnected FUSE mount, reset `ExecMainStatus` to zero, and returned `daemon_running=true` plus `mount_healthy=true` with exactly one restart.
4. `fs service start --apply` also stopped and restarted the unit explicitly, produced a new main PID, and restored a healthy mount.
5. `fs service stop --apply` removed the mount and left its ordinary backing directory at mode `0500`.
6. A CLI-level real FUSE regression now starts `fs serve`, kills it with `SIGKILL`, starts the same command against the stale mount, verifies recovery, then uses `SIGTERM` for a clean `0500` shutdown.
7. The validation unit, enable symlink, process, mount, build toolchain, and temporary data were removed after the gate.

`systemd --user` must already be available to the invoking user. A headless machine that must start the user service before login may require an administrator to enable user lingering. CodexFold does not self-elevate or change linger policy.

## Reproduction Gates

```bash
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
CGO_ENABLED=1 go test -tags fuse ./... -count=1 -timeout 5m
CODEXFOLD_RUN_FUSE3_TEST=1 CGO_ENABLED=1 go test -race -tags "fuse fuse3" ./internal/mountfs -count=1 -timeout 5m
CODEXFOLD_RUN_SYSTEMD_USER_TEST=1 go test ./internal/service -count=1 -timeout 2m
./scripts/test-install.sh /path/to/codexfold codex
```
