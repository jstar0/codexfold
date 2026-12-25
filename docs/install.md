# Install and update

[简体中文](install.zh-CN.md) · [All documentation](README.md)

CodexFold runs a small filesystem on your computer that provides Codex's session folders. After the installation, `~/.codex/sessions` and `~/.codex/archived_sessions` are links to it. The paths stay the same, and Codex works as usual. Sessions that have been idle for an hour are folded automatically.

This is a preview, so back up `~/.codex` first.

## Linux

Tested on Ubuntu 22.04, 24.04 and 26.04. It needs a systemd user session and FUSE3.

1. Install FUSE3.

   ```bash
   sudo apt install fuse3
   ```

   v0.6.0-beta.1 and older also need `lsof` and fold nothing without it: `sudo apt install lsof`.

2. Download the Linux archive from [Releases](https://github.com/jstar0/codexfold/releases) and put `codexfold` and `codexfold-app` in a folder where they can stay and that is on your `PATH`, such as `~/.local/bin`.

3. Close Codex, then run:

   ```bash
   codexfold fs service install --apply --canonical-namespace
   codexfold fs namespace activate --apply
   ```

4. On a desktop, add the tray icon and the window:

   ```bash
   sudo apt install libwebkit2gtk-4.1-0
   codexfold-app install
   ```

   They show how much space you have saved and have the switch for automatic folding. GNOME on Debian and Fedora has no tray; open CodexFold from the app list there.

You can open Codex again now. The service starts when you log in. On a machine you only reach over SSH, run `sudo loginctl enable-linger "$USER"` so that it keeps running after you log out.

Or build it yourself:

```bash
sudo apt install fuse3 libfuse3-dev gcc    # Fedora: fuse3 fuse3-devel gcc
CGO_ENABLED=1 go install -tags "fuse fuse3" github.com/jstar0/codexfold/cmd/codexfold@main
go install github.com/jstar0/codexfold/cmd/codexfold-app@main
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

For every `codexfold` command in these documents, first run `cd "$HOME/Library/Application Support/CodexFold"` on macOS and write `./codexfold`.

## Windows

Codex cannot read folded sessions on Windows yet, so only the [command line](command-line.md) is available. If you mounted your session folders with v0.5.0-beta.1 or earlier, first go back to ordinary folders with that version, as [its guide](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md) describes.

## Check that it works

On Linux and macOS, run:

```bash
codexfold fs service status
```

It works when the line starts with `daemon=true` and has `mount=true`. On Linux, `supervisor=false` is normal. Nothing is folded until a session has been idle for an hour.

## Update

Quit Codex completely first, or the command refuses. Everything already folded stays readable. If the new version does not start, the old one is put back.

- **Linux**: unpack the new version in another folder and run `codexfold fs service update-binary ./codexfold --apply` there. For the tray icon and window, run `codexfold-app quit`, replace `codexfold-app` with the new one and run `codexfold-app install`.
- **macOS**: run `git pull && ./scripts/build-macos.sh` in the source folder, then the install command it prints.

## What it adds to your system

| | Linux | macOS |
|---|---|---|
| The programs | `codexfold` and `codexfold-app`, where you put them | `~/Applications/CodexFoldFSKit.app` and `~/Library/Application Support/CodexFold` |
| Starts at login | `~/.config/systemd/user/com.codexfold.fs.service` | The files in `~/Library/LaunchAgents` with `codexfold` in their name |
| The tray icon and window | `codexfold.desktop` in `~/.config/autostart` and `~/.local/share/applications`, an icon in `~/.local/share/icons`, and `~/.local/state/codexfold` | In the App |
| Folded content | `~/.codex/fold-store` | The same |
| Files not folded yet | `~/.codex/fold-native` | The same |
| Mount point | `~/.codex/fold-fs` | The same |

CodexFold runs as you and needs no administrator rights. The `sudo` above only installs system packages or lets the service keep running after you log out. To undo all of it, see [Turn off and remove](turn-off.md).
