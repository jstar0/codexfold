# Turn off and remove

[简体中文](turn-off.zh-CN.md) · [All documents](README.md)

Three commands write every file back in full. Your session folders become ordinary folders again, with every file in them. To only pause folding, see [Settings](settings.md#pause-folding).

## Turn it off

Close Codex first, and make sure the disk has room for everything at its original size. The macOS App shows that size; on Linux, run `du -shcL --apparent-size ~/.codex/sessions ~/.codex/archived_sessions`.

```bash
codexfold fs restore-all --apply
codexfold fs service stop --apply
codexfold fs namespace deactivate --apply
```

On macOS, run `cd "$HOME/Library/Application Support/CodexFold"` first and write `./codexfold` instead of `codexfold`.

The first command writes back every file, which takes a while with many sessions. If it reports files that were not written back, stop there: their content is still safe, and you can run it again once the cause is fixed. If you change your mind, `codexfold fs restore-all --cancel` resumes folding.

When all three are done, you can open Codex.

## Remove it

After that, `~/.codex/sessions` holds complete ordinary files, and the rest can go.

**Linux**

```bash
systemctl --user disable com.codexfold.fs.service
rm ~/.config/systemd/user/com.codexfold.fs.service
rm -r ~/.codex/fold-store ~/.codex/fold-native
```

Then delete the `codexfold` program itself.

**macOS**

Quit CodexFold in the menu bar, then delete:

- the files in `~/Library/LaunchAgents` with `codexfold` in their name
- `~/Applications/CodexFoldFSKit.app`
- `~/Library/Application Support/CodexFold`
- `~/.codex/fold-store` and `~/.codex/fold-native`

On both systems, keep `~/.codex/fold-fs`. It holds only two links and takes no space, and paths that Codex saved while CodexFold was on still open through them.
