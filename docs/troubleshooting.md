# Troubleshooting

[简体中文](troubleshooting.zh-CN.md) · [All documentation](README.md)

First check whether the service is running. The window of CodexFold says so too. On Windows, run `cd "$env:LOCALAPPDATA\Programs\CodexFold"` first and write `.\codexfold`. On macOS, run `cd "$HOME/Library/Application Support/CodexFold"` first and write `./codexfold`.

```bash
codexfold fs service status
```

It is fine when the line starts with `daemon=true` and has `mount=true`.

## A session does not open, or the session folder is empty

Do not create a new session folder or put files into `~/.codex/fold-fs`. That would split your sessions between two places. When the service has stopped, the session folder looks empty. Start it and look again:

```bash
codexfold fs service start --apply
```

If the folder is still empty:

- **macOS**: CodexFold keeps repairing this by itself, which takes up to about ten minutes when something hangs. If it does not help, close Codex, which lets go of the folder, or restart the Mac.
- **Linux and Windows**: when CodexFold hangs, it repairs this by itself within about five minutes. While a program has a session open, it takes up to about twelve. That program then shows an error and has to open the session again. If it cannot mount, for example because `fuse3` or WinFsp is missing or a file lies in `~/.codex/fold-fs`, it goes on trying and comes back by itself once the cause is gone. The window says after ten seconds when one of the two is missing. For everything else, the log says what it is: `~/.codex/fold-store/service/logs/stderr.log`.
- **Ubuntu 26.04**, and the log says `fusermount3: mount failed: Permission denied`: this system lets people mount something only in their home folder, `/mnt`, `/media`, `/tmp` and `/run/user`. If `CODEX_HOME` points somewhere else, move that folder to one of these, best into your home folder.

## macOS cannot start the extension of CodexFold

CodexFold tries every remedy it has for about a minute, or for a few minutes when the extension does not answer at all. Then it mounts the sessions without the extension, through the NFS client that is part of macOS. You can go on working, and nothing leaves your Mac. It is only a stopgap: every write waits for the disk, about 4 milliseconds each, and Codex cannot compress old sessions meanwhile. `codexfold fs service status` says since when it is in use, and why.

CodexFold tries the extension again after a minute, then less and less often, at last every half hour. When it works, CodexFold goes back to it as soon as no program uses the sessions. If that does not happen:

1. A system update can turn the extension off. Turn CodexFold on again in **System Settings > General > Login Items & Extensions**.
2. Restart the Mac.

## Nothing gets folded

Check in this order:

1. Is automatic folding off? The App has the switch; without a desktop, see [Settings](settings.md).
2. Has the session been idle for an hour? One that is still open in Codex has to stop being written first.
3. Are 5 GB of disk free? Below that folding does not start. It continues by itself once there is room.
4. On Linux, what does the log `~/.codex/fold-store/service/logs/stderr.log` say?
   - `native writer probe requires lsof`: v0.6.0-beta.1 and older need that program. Update, or run `sudo apt install lsof`; the service does not need a restart.
   - `this disk does not support file leases`: CodexFold cannot tell which files are being written there, so it folds nothing. Some network drives are like that. `~/.codex` has to be on a local disk.

The App shows what it is doing. Without a desktop, look at `phase` in `~/.codex/fold-store/enrollment/status.json`: `idle` means it is waiting for the next check, `disabled` means it is off.

## Less space was saved than expected

- Old copies go only after the check, and files in use are left alone. Look again later, or after closing Codex.
- Time Machine keeps local snapshots on macOS, so the space can take up to 24 hours to become free.
- What you save depends on how much your sessions repeat. With only a few sessions, there is not much to save.

## Codex's storage page no longer shows my sessions

That page does not count linked folders, so your sessions disappear from it while CodexFold is on. None are missing. The CodexFold App shows how much space they take.

## The update does not run

Codex is not completely closed. Quit the desktop app, the command line and any `codex` in the background.

## Check that everything is intact

```bash
codexfold fs doctor
```

It rebuilds and compares every folded file without changing anything. With a few thousand sessions it takes several minutes.

## Still stuck

Open an [issue](https://github.com/jstar0/codexfold/issues) with your system version, `codexfold --version` and the output of `fs service status`. The App can export diagnostics, which contain no conversations. Please do not attach session files.
