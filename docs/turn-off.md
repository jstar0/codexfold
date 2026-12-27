# Turn off and remove

[简体中文](turn-off.zh-CN.md) · [All documentation](README.md)

Three commands write every file back in full. Your session folders become ordinary folders again, with every file in them. To only pause folding, see [Settings](settings.md#pause-folding).

## Turn it off

Close Codex first. On macOS, run `cd "$HOME/Library/Application Support/CodexFold"` and write `./codexfold` instead of `codexfold` in every command below.

**First, write every file back.** You need as much free disk space as all your sessions take at their original size, because the folded copy stays until you remove it below. The App shows that size; without a desktop, run `du -shcL --apparent-size ~/.codex/sessions ~/.codex/archived_sessions`. With many sessions this takes a while.

```bash
codexfold fs restore-all --apply
```

Continue only when it says `failed=0` and `ready_to_deactivate=true`. If a file could not be written back, its content is still there: fix the cause and run the command again. If you change your mind at this point, `codexfold fs restore-all --cancel` resumes folding.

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

Quit CodexFold in the menu bar, then delete:

- the files in `~/Library/LaunchAgents` with `codexfold` in their name
- `~/Applications/CodexFoldFSKit.app`
- `~/Library/Application Support/CodexFold`
- `~/.codex/fold-store` and `~/.codex/fold-native`

On both systems, keep `~/.codex/fold-fs`. It holds only two links and takes no space, and paths that Codex saved while CodexFold was on still open through them.
