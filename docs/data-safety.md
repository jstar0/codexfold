# How your data stays safe

[简体中文](data-safety.zh-CN.md) · [All documentation](README.md)

The old copy goes last. First CodexFold rebuilds the whole file from what it has stored, and only when its length and SHA-256 match the original is the old copy removed. If they do not match, the original stays and that session is not folded.

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/safe-dark.svg">
<img src="images/safe-light.svg" width="100%" alt="The content is stored, rebuilt and compared with the original, and only then is the folded copy the only one">
</picture>

1. The original is still there.
2. The content is stored once, and the whole file is rebuilt from it and compared with the original.
3. Only when every byte matches does the folded copy become the only one.

## When something goes wrong

| | |
|---|---|
| Codex writes to a session while it is being folded | The fold is cancelled, and the file stays with the new content in it. CodexFold tries again after another idle hour |
| A crash, a power cut or a restart | Every step is written to a journal first. At the next start, a half-finished step is either completed or undone |
| The disk is getting full | Below 5 GB free, folding does not start. Below 2.5 GB, a running fold stops, discards what it has produced and keeps the original file |
| The disk is completely full | New content cannot be written and Codex gets an error, as with an ordinary file. What is already there does not change |
| The service stops just after a write and the disk is full | In v0.6.0-beta.3 the last file may not open until you free space. The next version can open it read-only if the service can account for all the bytes and only needs room to record the write. Once there is space, it retries on its own |
| An update fails | The old version is put back, and folded sessions stay readable |
| CodexFold finds conflicting data | It stops, keeps both copies and tells you. It does not guess |

A power cut, a restart, a full disk, an update and a removal have all been done on Linux, comparing whole files every time, and all but the power cut on Windows. [Platform status](platform-status.md) says what has been tested on each system.

## You still need backups

Repeated content is stored once, so several sessions share it. If a file in `~/.codex/fold-store` is damaged or deleted, more than one session can be affected. Do not delete anything in there by hand.

There are two ways to back up:

- **Copy only the sessions.** While the service is running, copy `~/.codex/sessions` and `~/.codex/archived_sessions` like any folder. You get complete ordinary files that work without CodexFold. The copy has to follow links, as `cp -RL` and `rsync -aL` do.
- **Copy all of `~/.codex`**, including `fold-store`. This takes less space. Close Codex and run `codexfold fs service stop --apply`, make the copy, then run `codexfold fs service start --apply`. To restore, put the whole folder back where it was.

## Deleting a session in Codex

Deleted means deleted: its folded part goes too, and content it shares with other sessions stays for them. Archiving only moves a file and changes nothing in it.

## Privacy

Everything stays on your computer. CodexFold makes no network calls and collects no usage data, and the diagnostics it exports contain no conversations.
