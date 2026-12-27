# What is ready for your platform

Everything CodexFold decides is shared code: folding, writing, recovery, numbers and commands already work and are tested. A platform connects that code to one system. The six parts below are what macOS and Linux needed; for Windows the empty places are ready to fill in.

This is a head start, not a plan. If you have a better way or another order, take it. What counts is in [AGENTS.md](../AGENTS.md).

| Part | macOS | Linux | Windows |
|---|---|---|---|
| 1. Mount | done | done | to write: [`host_windows.go`](../internal/mountfs/host_windows.go), [`mount_probe_windows.go`](../internal/service/mount_probe_windows.go) |
| 2. System calls | done | done | to write: the four listed below |
| 3. Service | done | done | to write: [`windows.go`](../internal/service/windows.go) |
| 4. Install test | on the maintainer's Mac | done | to write: [`windows.sh`](../scripts/test-install/windows.sh) |
| 5. Release archive | the App, built from source | done | to write: the mount build in [`.goreleaser.yaml`](../.goreleaser.yaml) |
| 6. Interface | done | done: [`cmd/codexfold-app`](../cmd/codexfold-app) | the same program, ready; it needs the service of part 3 |

A part that is not written fails with a clear message instead of guessing.

The first Windows version, with a WinFsp mount, a service, a tray and an installer, is still readable at [`v0.5.0-beta.1`](https://github.com/jstar0/codexfold/tree/v0.5.0-beta.1). Take from it what fits the rules. It was removed because it had its own defaults, numbers and wording and was never mounted in CI.

## 1. Mount

Implement `Available` and `mountHost` in `internal/mountfs`. Pass every file operation to `HostOptions.Filesystem` and return its answer unchanged. [`host_linux.go`](../internal/mountfs/host_linux.go) and [`node_linux.go`](../internal/mountfs/node_linux.go) are the finished example, and [`TestMountActsLikeAnOrdinaryFolder`](../internal/mountfs/node_linux_test.go) shows how to prove one: it does the same random things in the mount and in an ordinary folder and compares every answer.

Then make `ProbeMount` tell a CodexFold mount that answers from an ordinary folder.

## 2. System calls

Folding needs these to be exact. Until a system has its own version, they refuse to run:

- Which files someone is writing to: `detectEnrollmentWriters` in [`internal/cli`](../internal/cli/fs_enroll_writer_linux.go).
- Renaming without ever replacing: `sessionDeletionRenameNoReplace` in [`internal/vfs`](../internal/vfs/session_deletion_rename_linux.go).
- Proving that a file is still the same file: `sessionDeletionObjectFromFile` in [`internal/vfs`](../internal/vfs/session_deletion_object_linux.go).
- Linking Codex's folders to the mount: [`internal/sessionns`](../internal/sessionns/activation.go) uses symbolic links, which Windows allows only with special rights.

## 3. Service

Implement `Format` and `Adapter` from [`platform.go`](../internal/service/platform.go). [`systemd.go`](../internal/service/systemd.go) is the shortest finished example. Installing, updating and rolling back are shared and call these two. `go test ./internal/service` checks the new one as soon as it is there.

## 4. Install test

[`scripts/test-install.sh`](../scripts/test-install.sh) installs, folds, writes, kills the service and uninstalls, and compares whole files after each step. Given Codex as a second argument, it also uses the real Codex the whole way and checks that it remembers everything; no account is needed. It is the same on every system. Write the few functions in `scripts/test-install/<system>.sh`; CI already calls it and runs it in full once there is a service.

On Windows, also take `mountfs`, `service` and `vfs` off the list of packages that [CI](../.github/workflows/ci.yml) leaves out.

## 5. Release archive

The archive carries the program with the mount, so nobody has to build it. The Linux build in `.goreleaser.yaml` is the example.

## 6. Interface

[DESIGN.md](../DESIGN.md) says what people see. An interface shows what the service has written and changes one file. It computes nothing. All paths are inside `<Codex home>/fold-store`.

Linux and Windows share one program, [`cmd/codexfold-app`](../cmd/codexfold-app). It works as soon as the service writes these files and `service.DefinitionBinary` and `service.DefinitionArguments` can read its definition. To ship it on Windows, add it to the archive with `-ldflags -H=windowsgui`.

| Shows | Read |
|---|---|
| Original size and size on disk | `fs/status/storage.json`: `logical_bytes`, `physical_bytes` |
| Number of folded files | `fs/status/managed.json`: `managedSessions` |
| How fast files are read and written | `fs/status/managed.json`: `read_bytes_total`, `written_bytes_total`, counted since the service started |
| What folding is doing | `enrollment/status.json` |
| Whether everything works | `codexfold fs service status --json` |
| The settings, and the only file it writes | `enrollment/policy.json` |

## What is open on Linux

The maintainer looks after Linux. Help is welcome, and each of these can be taken on its own:

- The tray icon and window on KDE and other desktops. So far only GNOME on Ubuntu is tested.
- A power cut and long everyday use on a physical machine. Crashes, a power cut, a full disk and an update have been tested in a virtual machine, on ext4, Btrfs and XFS.
- Fedora, Arch and others. So far only Ubuntu and Debian are tested.
- The Codex desktop app and the IDE extensions. So far only the Codex CLI is tested.
