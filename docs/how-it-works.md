# How it works

[简体中文](how-it-works.zh-CN.md) · [All documentation](README.md)

Codex writes every session to a log file, and the same instructions, file contents and tool output end up in many of them. CodexFold stores that content once. A small filesystem then gives Codex the complete files at the paths it already uses.

## Folding

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/how-dark.svg">
<img src="images/how-light.svg" width="100%" alt="Three sessions share the same pieces, each piece is stored once, and a continued session gets its new messages at the end">
</picture>

1. When a session has been idle for an hour, CodexFold cuts the file into small pieces. The content decides where to cut, so a few extra lines at the front do not hide that the rest is the same.
2. Each piece is identified by its SHA-256. If the store already has it, only a reference is noted. If not, it is stored, and the pieces are compressed together.
3. Each file keeps a list of its pieces and their order.

Compressing a file on its own only saves what repeats inside that file. Folding also saves what different sessions have in common. The [README](../README.md#keep-working-without-unpacking) compares the two.

## Reading

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/read-dark.svg">
<img src="images/read-light.svg" width="100%" alt="Only the part of the file being read is unpacked">
</picture>

Only the part of a file that Codex asks for is unpacked. Nothing has to be restored first, and no unpacked copy is left on the disk. The name, the size and the content are the same as before folding.

## Writing

- **Continuing a session**: new messages are stored as they are, behind the folded part. The folded part does not change and is not unpacked.
- **Changing something further up**: the whole file is written back first and then changed. Continuing a session in Codex never does this.
- **Archiving, renaming, deleting**: these work as in an ordinary folder, without folding again.

## Will new messages be folded later?

Yes, once enough has come together: at least 1 MB, and at least a sixteenth of the file. When the session has been idle for an hour again, the whole file is folded anew. A file of 1 MB or more that a program changed further up is folded again in the same way. So is a file of any size that a program put in the place of a folded one.

The new copy takes over only after it was read back and matched, and only while no program has the file open. The old one is removed after that.

## What if Codex changes its log format?

Folding and restoring keep working. CodexFold treats a file as a series of bytes and only looks for bytes that are the same. It does not interpret conversations, depend on file names or a log format, or read Codex's database.

The [architecture](dev/architecture.md) has the details of the design and the approaches that were rejected.
