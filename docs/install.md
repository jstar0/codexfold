# Install and update

[简体中文](install.zh-CN.md) · [All documentation](README.md)

CodexFold runs a small filesystem on your computer that provides Codex's session folders. After the installation, `~/.codex/sessions` and `~/.codex/archived_sessions` are links to it. The paths stay the same, and Codex works as usual. Sessions that have been idle for an hour are folded automatically.

This is a preview, so back up `~/.codex` first.

## Linux

Tested on Ubuntu 22.04, 24.04 and 26.04, Fedora 45 and Arch Linux. It needs a systemd user session and FUSE3. Fedora comes with FUSE3; the others have it in the package `fuse3`.

1. Download the Linux archive from [Releases](https://github.com/jstar0/codexfold/releases), unpack it, and run this in the new folder:

   ```bash
   ./codexfold-app
   ```

2. Quit Codex and click **Enable CodexFold**. The window says what is still missing, and when you can open Codex again.

That is all. Both programs are now in `~/.local/bin`, and you can delete the download. The tray icon shows how much space you have saved and has the switch for automatic folding. GNOME on Debian and Fedora has no tray; open CodexFold from the app list there. If no window opens, WebKitGTK is missing. Run `sudo apt install libwebkit2gtk-4.1-0`, on Fedora `sudo dnf install webkit2gtk4.1`, or on Arch `sudo pacman -S webkit2gtk-4.1`.

The window can also turn off Codex's own compression, which works against folding. [Settings](settings.md#codexs-own-compression) says why.

**Without a desktop**, close Codex and run this in the new folder instead:

```bash
sudo apt install fuse3    # Arch: sudo pacman -S fuse3
./codexfold setup start --apply --codex-compression-off
```

The service starts when you log in. On a machine you only reach over SSH, run `sudo loginctl enable-linger "$USER"` so that it keeps running after you log out.

v0.6.0-beta.2 and older cannot set themselves up yet. Follow [their own guide](https://github.com/jstar0/codexfold/blob/v0.6.0-beta.2/docs/install.md#linux).

Or build it yourself:

```bash
sudo apt install fuse3 gcc    # Fedora: the same names
go install github.com/jstar0/codexfold/cmd/codexfold@main
go install github.com/jstar0/codexfold/cmd/codexfold-app@main
```

## macOS

It needs macOS 26 or later. One download works on Apple silicon and Intel Macs, and Apple has notarized it.

1. Download `codexfold_…_macos_universal.zip` from [Releases](https://github.com/jstar0/codexfold/releases) and open it. Move **CodexFoldFSKit** to your Applications folder and open it there. The `.sha256` file next to the download has its SHA-256. The two `darwin` archives contain only the command-line tool.

2. Allow the extension, quit Codex and click **Enable CodexFold**. The window opens the right page of System Settings for you, and says when you can open Codex again.

That is all. The menu bar shows how much space you have saved and has the switch for automatic folding. The service starts when you log in.

The window can also turn off Codex's own compression, which works against folding. [Settings](settings.md#codexs-own-compression) says why.

v0.6.0-beta.5 has no such window yet. Follow [its own guide](https://github.com/jstar0/codexfold/blob/ebd6df069a8732764596a76e4beda55bd242ba5a/docs/install.md#macos). Before step 2 there, open the App once and turn on CodexFold in **System Settings > General > Login Items & Extensions**. Otherwise the installation often fails after two minutes.

<details>
<summary>Build from source instead</summary>

You need Xcode 26 or later, Go 1.26 and a paid Apple Developer Program membership to sign the filesystem extension yourself. Sign in to your developer account in Xcode.

```bash
git clone https://github.com/jstar0/codexfold && cd codexfold
./scripts/build-macos.sh
```

Run the command that the script prints at the end. It puts the App into `~/Applications` and opens it. Then go on with step 2 above.

</details>

For every `codexfold` command in these documents, first run `cd "$HOME/Library/Application Support/CodexFold"` on macOS and write `./codexfold`. If Linux does not find `codexfold`, log in again, or write `~/.local/bin/codexfold`.

## Windows

Tested on Windows 11, on an NTFS disk.

If you mounted your session folders with v0.5.0-beta.1 or earlier, first go back to ordinary folders with that version, as [its guide](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md) describes.

1. Download `codexfold_…_windows_x86_64_setup.exe` from [Releases](https://github.com/jstar0/codexfold/releases) and open it. The file is not signed yet, so Windows may say **Windows protected your PC**: choose **More info**, then **Run anyway**. `checksums.txt` on the same page has its SHA-256. If Smart App Control or your antivirus blocks the file without such a choice, it cannot be installed yet.

2. Click **Install**. Windows asks for permission once. The programs are copied and the window of CodexFold opens. Your sessions have not been touched yet.

3. Close Codex and click **Enable CodexFold** in that window. It says when you can open Codex again.

That is all. The tray icon shows how much space you have saved and has the switch for automatic folding. The service starts when you sign in.

For the `codexfold` commands in these documents, first run `cd "$env:LOCALAPPDATA\Programs\CodexFold"` in PowerShell and write `.\codexfold`.

The permission is for WinFsp, the driver behind the mount, which the setup brings along, and for one of its settings, `MountUseMountmgrFromFSD`. It lets WinFsp register a mount with Windows for people who are not administrators. Without that, Windows cannot tell Codex the real path of a session, and Codex refuses to resume it. The setting holds for every program on the computer that uses WinFsp, and WinFsp leaves it off by default. Removing CodexFold puts it back and removes the WinFsp it installed, unless somebody else on the computer uses CodexFold too. If you had WinFsp already, it stays as it was, and if the setting was on too, Windows does not ask. CodexFold itself runs without administrator rights.

The window can also turn off Codex's own compression, which works against folding. [Settings](settings.md#codexs-own-compression) says why.

**Without the setup**, install [WinFsp](https://winfsp.dev/rel/) 2.1 or newer, put `codexfold.exe` and `codexfold-service.exe` from the Windows archive together in a folder where they can stay and that is on your `PATH`, close Codex and run this. There is no tray icon then.

```powershell
codexfold setup start --apply --codex-compression-off
```

Or build it yourself:

```powershell
go install github.com/jstar0/codexfold/cmd/codexfold@main
go install -ldflags=-H=windowsgui github.com/jstar0/codexfold/cmd/codexfold-service@main
```

CodexFold uses [WinFsp - Windows File System Proxy](https://github.com/winfsp/winfsp), Copyright (C) Bill Zissimopoulos.

## Check that it works

Run:

```bash
codexfold fs service status
```

It works when the line starts with `daemon=true` and has `mount=true`. On Linux, `supervisor=false` is normal. Nothing is folded until a session has been idle for an hour.

## Update

Quit Codex completely first, or the command refuses. Existing folds need no conversion. If the new version does not start, the old one is put back. If a session already reads back as zeros or cannot be opened, see [what an update can recover](releases/v0.6.0-beta.4.md) before removing anything.

- **Linux**: unpack the new version in another folder and run `codexfold fs service update-binary ./codexfold --apply` there. For the tray icon and window, run `codexfold-app quit`, replace `~/.local/bin/codexfold-app` with the new one and run `codexfold-app install`.
- **macOS**: choose **… → Quit CodexFold menu bar** in the menu bar first. Unpack the new version in your Downloads folder and run this. It replaces the App where it is, so do not move the new one yourself.

  ```bash
  app="$HOME/Downloads/CodexFoldFSKit.app"
  "$app/Contents/Helpers/codexfold" fs service install --apply --frontend native-fskit --canonical-namespace \
    --binary "$HOME/Library/Application Support/CodexFold/codexfold" \
    --binary-source "$app/Contents/Helpers/codexfold" --fskit-app-source "$app"
  ```

  For a source build, run `git pull && ./scripts/build-macos.sh` in the source folder, then the command it prints. Replacing a different App requires a higher build number. If you built 127 yourself, keep it until a newer build is available.
- **Windows**: open the new setup and click **Update**. Without the setup, unpack the new version in another folder and run `.\codexfold.exe fs service update-binary .\codexfold.exe --apply` there. It replaces `codexfold-service.exe` too, so leave both programs together.

## What it adds to your system

| | Linux | macOS | Windows |
|---|---|---|---|
| The programs | `codexfold` and `codexfold-app` in `~/.local/bin`. They stay where they are if that folder is on your `PATH` | `CodexFoldFSKit.app` in the Applications folder you chose, and `~/Library/Application Support/CodexFold` | `%LOCALAPPDATA%\Programs\CodexFold`, with an entry under **Settings > Apps**. Without the setup, where you put them |
| Starts at login | `~/.config/systemd/user/com.codexfold.fs.service` | The files in `~/Library/LaunchAgents` with `codexfold` in their name | The task `com.codexfold.fs-` and your user ID in the Task Scheduler, and `%USERPROFILE%\.codexfold` |
| The tray icon and window | `codexfold.desktop` in `~/.config/autostart` and `~/.local/share/applications`, an icon in `~/.local/share/icons`, and `~/.local/state/codexfold` | In the App | The value `CodexFold` in `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, `CodexFold` in the Start menu, and `%LOCALAPPDATA%\CodexFold` |
| Codex's settings | One line in `~/.codex/config.toml`, if you let CodexFold turn off Codex's own compression | The same | The same |
| Folded content | `~/.codex/fold-store` | The same | The same |
| Files not folded yet | `~/.codex/fold-native` | The same | The same |
| Mount point | `~/.codex/fold-fs` | The same | The same |
| Driver and settings of the system | None | Other copies of the App are taken off the list that macOS picks an extension from. The copies stay | WinFsp, if it was missing, its setting `MountUseMountmgrFromFSD`, if it was off, and `HKLM\SOFTWARE\CodexFold`, which remembers what was there before |

CodexFold runs as you and needs no administrator rights. On Windows, WinFsp and its setting do. The `sudo` above only installs system packages or lets the service keep running after you log out. To undo all of it, see [Turn off and remove](turn-off.md).
