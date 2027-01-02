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

That is all. Both programs are now in `~/.local/bin`, and you can delete the download. The tray icon shows how much space you have saved and has the switch for automatic folding. GNOME on Debian and Fedora has no tray; open CodexFold from the app list there. If no window opens, run `sudo apt install libwebkit2gtk-4.1-0`.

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

[Download the universal Mac app](https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip) · [SHA-256](https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip.sha256)

One ZIP works on Apple silicon and Intel Macs running macOS 26 or later. The app is signed with Developer ID and notarized by Apple. You can install it from Terminal without Xcode or a developer account. The two `darwin` archives on the release page contain only the command-line tool.

1. Back up `~/.codex` and quit Codex. Download both files above. In Terminal, go to the folder containing the ZIP and its checksum. Check the download and continue only if the result is `OK`.

   ```bash
   shasum -a 256 -c codexfold_0.6.0-beta.5_macos_universal.zip.sha256
   ```

2. Unzip the file. From the folder containing `CodexFoldFSKit.app`, run the following commands. They install the app in `~/Applications` and start the background service. Opening the app alone does not install the service.

   ```bash
   app="$PWD/CodexFoldFSKit.app"
   cli="$app/Contents/Helpers/codexfold"
   "$cli" fs service install --apply --frontend native-fskit --canonical-namespace \
     --binary "$HOME/Library/Application Support/CodexFold/codexfold" \
     --binary-source "$cli" --fskit-app-source "$app"
   ```

3. If prompted, enable CodexFold in **System Settings → General → Login Items & Extensions**. If installation stopped because the extension was disabled, repeat step 2 after enabling it. Once installation succeeds, keep Codex closed and run the command below to switch the session folders over.

   ```bash
   "$HOME/Library/Application Support/CodexFold/codexfold" fs namespace activate --apply
   ```

Check the service before reopening Codex. The output should include both `daemon=true` and `mount=true`.

```bash
"$HOME/Library/Application Support/CodexFold/codexfold" fs service status
```

The menu bar shows how much space you have saved and lets you pause automatic folding.

<details>
<summary>Build from source instead</summary>

You need Xcode 26 or later, Go 1.26 and a paid Apple Developer Program membership to sign the filesystem extension yourself. Sign in to your developer account in Xcode.

```bash
git clone https://github.com/jstar0/codexfold && cd codexfold
./scripts/build-macos.sh
```

Run the install command printed by the script, then follow step 3 above.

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
- **macOS** — Choose **… → Quit CodexFold menu bar** in the menu bar first. For the download, follow the [Mac instructions](#macos) to verify and install the new ZIP. For a source build, run `git pull && ./scripts/build-macos.sh` in the source folder, then the install command it prints. Replacing a different app requires a higher build number. If you built 127 yourself, keep it until a newer build is available.
- **Windows**: open the new setup and click **Update**. Without the setup, unpack the new version in another folder and run `.\codexfold.exe fs service update-binary .\codexfold.exe --apply` there. It replaces `codexfold-service.exe` too, so leave both programs together.

## What it adds to your system

| | Linux | macOS | Windows |
|---|---|---|---|
| The programs | `codexfold` and `codexfold-app` in `~/.local/bin`. They stay where they are if that folder is on your `PATH` | `~/Applications/CodexFoldFSKit.app` and `~/Library/Application Support/CodexFold` | `%LOCALAPPDATA%\Programs\CodexFold`, with an entry under **Settings > Apps**. Without the setup, where you put them |
| Starts at login | `~/.config/systemd/user/com.codexfold.fs.service` | The files in `~/Library/LaunchAgents` with `codexfold` in their name | The task `com.codexfold.fs-` and your user ID in the Task Scheduler, and `%USERPROFILE%\.codexfold` |
| The tray icon and window | `codexfold.desktop` in `~/.config/autostart` and `~/.local/share/applications`, an icon in `~/.local/share/icons`, and `~/.local/state/codexfold` | In the App | The value `CodexFold` in `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`, `CodexFold` in the Start menu, and `%LOCALAPPDATA%\CodexFold` |
| Codex's settings | One line in `~/.codex/config.toml`, if you let CodexFold turn off Codex's own compression | The same | The same |
| Folded content | `~/.codex/fold-store` | The same | The same |
| Files not folded yet | `~/.codex/fold-native` | The same | The same |
| Mount point | `~/.codex/fold-fs` | The same | The same |
| Driver and settings of the system | None | Other copies of the App are taken off the list that macOS picks an extension from. The copies stay | WinFsp, if it was missing, its setting `MountUseMountmgrFromFSD`, if it was off, and `HKLM\SOFTWARE\CodexFold`, which remembers what was there before |

CodexFold runs as you and needs no administrator rights. On Windows, WinFsp and its setting do. The `sudo` above only installs system packages or lets the service keep running after you log out. To undo all of it, see [Turn off and remove](turn-off.md).
