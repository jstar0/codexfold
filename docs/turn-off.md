# Turn off and remove

[简体中文](turn-off.zh-CN.md) · [All documentation](README.md)

On Windows, remove CodexFold under **Settings > Apps**: it writes every file back and takes everything away, and you can skip [to the end](#windows). Elsewhere, three commands write every file back in full. Your session folders become ordinary folders again, with every file in them. To only pause folding, see [Settings](settings.md#pause-folding).

## Turn it off

Close Codex first. On macOS, click the CodexFold icon and choose **… → Quit CodexFold menu bar**. This prevents macOS from relaunching it when the service stops. Then run `cd "$HOME/Library/Application Support/CodexFold"` and write `./codexfold` instead of `codexfold` in every command below.

**First, write every file back.** You need as much free disk space as all your sessions take at their original size, because the folded copy stays until you remove it below. The App shows that size; without a desktop, run `du -shcL --apparent-size ~/.codex/sessions ~/.codex/archived_sessions`. With many sessions this takes a while.

```bash
codexfold fs restore-all --apply
```

Continue only when it says `failed=0` and `ready_to_deactivate=true`. If a file could not be written back, keep `fold-store`, `fold-native` and the session folders. Check the reason shown for that file before trying again. If you change your mind at this point, `codexfold fs restore-all --cancel` resumes folding.

This works as well when CodexFold cannot mount its file system, for example without access to `/dev/fuse` or after WinFsp was removed. On macOS it also works when the file system is mounted and no longer answers. It then first waits up to 30 seconds for the service to let go of the files. If the service itself hangs on Linux or Windows, it is ended after that time, and programs that were waiting for a file get an error.

On older stores, a pack may be missing part of a file. CodexFold can use the original it kept if the length and SHA-256 match the folded base. It then adds any later appends. If it cannot verify the original, it stops restoring that file.

**Then stop the service and bring back the ordinary folders.**

```bash
codexfold fs service stop --apply
```

```bash
codexfold fs namespace deactivate --apply
```

If CodexFold had turned off Codex's own compression, the last command also puts that setting back. You can open Codex again now.

## Remove it

After that, `~/.codex/sessions` holds complete ordinary files, and the rest can go.

**Look at `only_in_store` in the output of `restore-all` first.** If it is not 0, some sessions that were folded by hand, for example with `fold --remove-source`, have no ordinary file, and deleting `fold-store` would lose them. The lines below it list them. Put back each one you want to keep with `codexfold materialize <session-id>`.

**Linux**

```bash
codexfold-app remove
systemctl --user disable com.codexfold.fs.service
rm ~/.config/systemd/user/com.codexfold.fs.service
rm -r ~/.codex/fold-store ~/.codex/fold-native
```

Skip the first line if you never installed the tray icon. Then delete the programs `codexfold` and `codexfold-app` themselves, in `~/.local/bin` or where you put them.

**macOS**

Once the menu bar app has quit and the session folders are back to normal, remove these files.

- the files in `~/Library/LaunchAgents` with `codexfold` in their name
- `CodexFoldFSKit.app` in `/Applications` or `~/Applications`
- `~/Library/Application Support/CodexFold`
- `~/Library/Group Containers/group.vip.jstar.codexfold`
- `~/.codex/fold-store` and `~/.codex/fold-native`

### Windows

**With the setup**: close Codex, then open **Settings > Apps**, choose CodexFold and **Uninstall**. It first writes every session back, for which you need as much free space as they take at their original size. If one cannot be written back, nothing is removed. If a session you folded by hand has no ordinary file any more, or its record is damaged, it names it first. You can cancel and put it back, or choose to delete it for good and go on. Then everything CodexFold added goes, and the setting of WinFsp and Codex's own compression are as before. WinFsp itself goes only if the setup installed it and no other program uses it. WinFsp and its setting stay while somebody else on the computer uses CodexFold. Windows asks for permission if WinFsp or its setting has to be changed.

**Without the setup**, turn it off as above, then run in PowerShell:

```powershell
schtasks /Delete /F /TN "com.codexfold.fs-$([Security.Principal.WindowsIdentity]::GetCurrent().User)"
Remove-Item -Recurse "$HOME\.codexfold", "$HOME\.codex\fold-store", "$HOME\.codex\fold-native"
```

Then delete `codexfold.exe` and `codexfold-service.exe`. If you skip the first line, the task and `.codexfold` remove themselves the next time you sign in, as long as the two programs are still there.

If CodexFold turned on the setting `MountUseMountmgrFromFSD` of WinFsp, `fs namespace deactivate` puts it back, and Windows asks for permission. It stays on while somebody else on the computer uses CodexFold. If you refuse, the command prints what to run later. If nothing else needs WinFsp, uninstall it under **Settings > Apps**.

On every system, keep `~/.codex/fold-fs`. It holds only two links and takes no space, and paths that Codex saved while CodexFold was on still open through them. Keep the small file `~/.codex/.codexfold-retired-mount` as well: it tells a later installation that these links are from CodexFold.
