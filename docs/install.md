# Install and update

[简体中文](install.zh-CN.md) · [All documents](README.md)

Once it is installed you can forget about it: sessions that have been idle for an hour are folded, and Codex works as usual. This is a preview, so back up `~/.codex` first.

## Linux

Tested on Ubuntu 22.04, 24.04 and 26.04. It needs a systemd user session, FUSE3 and `lsof`.

1. Install the two packages. Without `lsof` CodexFold cannot tell which files are being written, and folds nothing.

   ```bash
   sudo apt install fuse3 lsof
   ```

2. Download the Linux archive from [Releases](https://github.com/jstar0/codexfold/releases) and put `codexfold` in a folder where it can stay and that is on your `PATH`, such as `~/.local/bin`.

3. Close Codex, then run:

   ```bash
   codexfold fs service install --apply --canonical-namespace
   codexfold fs namespace activate --apply
   ```

You can open Codex again now. The service starts when you log in. On a machine you only reach over SSH, run `sudo loginctl enable-linger "$USER"` so that it keeps running after you log out.

Or build it yourself:

```bash
sudo apt install fuse3 libfuse3-dev gcc    # Fedora: fuse3 fuse3-devel gcc
CGO_ENABLED=1 go install -tags "fuse fuse3" github.com/jstar0/codexfold/cmd/codexfold@main
```

## macOS

It needs macOS 27, Xcode 27 and Go 1.26. Apple lets only paid developers sign a filesystem extension, so Xcode must also be signed in to a paid developer account. Without one you cannot install it yet: there is no signed and notarized download.

1. Download and build it.

   ```bash
   git clone https://github.com/jstar0/codexfold && cd codexfold
   ./scripts/build-macos.sh
   ```

2. Run the install command that the script prints at the end. If macOS asks, turn on CodexFold in **System Settings > General > Login Items & Extensions**.

3. Close Codex, then run:

   ```bash
   "$HOME/Library/Application Support/CodexFold/codexfold" fs namespace activate --apply
   ```

The menu bar shows how much space you have saved and has the switch for automatic folding.

## Windows

Codex cannot read folded sessions on Windows yet, so only the [command line](command-line.md) is available. If you mounted your session folders with v0.5.0-beta.1, first go back to ordinary folders with that version, as [its guide](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md) describes.

## Check that it works

```bash
codexfold fs service status
```

It works when the line starts with `daemon=true` and has `mount=true`. On Linux, `supervisor=false` is normal. Nothing is folded until a session has been idle for an hour.

## Update

Quit Codex completely first, or the command refuses. Everything already folded stays readable. If the new version does not start, the old one is put back.

- **Linux**: unpack the new version in another folder and run `codexfold fs service update-binary ./codexfold --apply` there.
- **macOS**: run `git pull && ./scripts/build-macos.sh` in the source folder, then the install command it prints.

## What it adds to your system

| | Linux | macOS |
|---|---|---|
| The program | `codexfold`, where you put it | `~/Applications/CodexFoldFSKit.app` and `~/Library/Application Support/CodexFold` |
| Starts at login | `~/.config/systemd/user/com.codexfold.fs.service` | The files in `~/Library/LaunchAgents` with `codexfold` in their name |
| Folded content | `~/.codex/fold-store` | The same |
| Files not folded yet | `~/.codex/fold-native` | The same |
| Mount point | `~/.codex/fold-fs` | The same |

`~/.codex/sessions` and `~/.codex/archived_sessions` become links to the mount point, so their paths stay the same. CodexFold itself never needs administrator rights. The `sudo` above only installs system packages. To undo all of it, see [Turn off and remove](turn-off.md).
