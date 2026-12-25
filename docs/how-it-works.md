# How it works

[简体中文](how-it-works.zh-CN.md) · [All documents](README.md)

Codex writes every session to a log file, and the same instructions, file contents and tool output end up in many of them. CodexFold stores that content once. A small filesystem then gives Codex the complete files at the paths it already uses.

## Folding

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/how-dark.svg">
<img src="images/how-light.svg" width="100%" alt="Three sessions share the same pieces, each piece is stored once, and a continued session gets its new turn at the end">
</picture>

1. When a session has been idle for an hour, CodexFold cuts the file into small pieces. The content decides where to cut, so a few extra lines at the front do not hide that the rest is the same.
2. Each piece is identified by its SHA-256. If the store already has it, only a reference is noted. If not, it is stored, and the pieces are compressed together.
3. Each file keeps a list of its pieces and their order.

Compressing a file on its own only saves what repeats inside that file. Folding also saves what different sessions have in common. The [front page](../README.md#folded-and-still-in-use) compares the two.

## Reading

<picture>
<source media="(prefers-color-scheme: dark)" srcset="images/read-dark.svg">
<img src="images/read-light.svg" width="100%" alt="Only the part of the file being read is unpacked">
</picture>

Only the part of a file that Codex asks for is unpacked. Nothing has to be restored first, and no unpacked copy is left on the disk. The name, the size and the content are the same as before folding.

## Writing

- **Continuing a session**: the new turn is stored as it is, behind the folded part. The folded part does not change and is not unpacked.
- **Changing something further up**: the whole file is written back first and then changed. Continuing a session in Codex never does this.
- **Archiving, renaming, deleting**: these work as in an ordinary folder, without folding again.

What was added after folding is not folded a second time yet. It stays stored as it is.

## Why a Codex update is no problem

CodexFold sees only bytes. It decides nothing from a file's name, format or contents, and does not read Codex's database. A format it has never seen still folds and still comes back exactly.

The [architecture](dev/architecture.md) has the details of the design and the approaches that were rejected.
