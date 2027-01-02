# Architecture

How CodexFold is built and why. [How it works](../how-it-works.md) is the short version for users. The rules for contributors are in [AGENTS.md](../../AGENTS.md).

## What always holds

These are the product. An implementation may be replaced, these may not be weakened:

1. Codex opens and continues a folded session at its usual path. It is never patched and cannot tell the difference.
2. Every read returns the original bytes, and every file operation Codex uses behaves as on an ordinary file.
3. Repeated content is stored once, at whatever position it occurs and across unrelated sessions. Every session stays independently writable.
4. Adding to a file never unpacks its folded part.
5. A crash, a restart, an interrupted fold or a failed update never loses a byte and never leaves two possible answers. If the state is contradictory, everything is kept and the user is told.
6. An original is removed only after the whole file has been rebuilt from the store and matches in length and SHA-256.
7. A file is only bytes. Its name, format and contents, Codex's database and Codex's version never decide anything.
8. Moving and archiving never delete. Deleting deletes, including the folded content that nothing else uses.
9. A folder whose mount is missing is empty and read-only, so nothing can be written to the wrong place.

## The parts

```text
Codex CLI, desktop app, IDE extensions
        │  ordinary file operations on ~/.codex/sessions (a link into the mount)
        ▼
Linux: FUSE protocol, in Go            internal/mountfs/host_linux.go, node_linux.go
macOS: Swift FSKit extension           platform/darwin/fskit/Extension
        │  macOS only: versioned protocol over a Unix socket, internal/fskitproto
        ▼
the daemon, codexfold fs serve
        ├─ names and file operations   internal/mountfs
        ├─ folded files                internal/vfs
        ├─ objects and packs           internal/fold, internal/cdc, internal/pack
        ├─ automatic folding           internal/enroll, internal/cli/fs_enroll*.go
        └─ space limits                internal/storage
```

| Package | Job |
|---|---|
| `mountfs` | Answers file operations, holds the record of names, talks to the platform's mount |
| `vfs` | One folded file: base, added content, writable copy, locks, generations, journal |
| `fold`, `cdc`, `jsonraw` | Split, store, rebuild, verify, collect garbage |
| `pack` | Pack files, their index, verification, removal of loose objects |
| `enroll` | Which files are due, the settings file, progress |
| `nativezst`, `codexzstd` | Files that Codex itself has compressed: folded, and given back as the same `.zst` bytes |
| `sessionns`, `nsroots` | Link Codex's folders to the mount and back; which folders are served |
| `service` | launchd and systemd, health, updates with rollback |
| `storage` | Free space reserve and size limits |
| `desktop` | The tray icon and window on Linux and Windows. They read what the service writes, as the macOS App does |
| `scan`, `contain`, `family`, `archive`, `prune` | The commands for ordinary files, which do read Codex's database to find a session |

A new platform needs a mount, a few system calls and a service definition. [platform/README.md](../../platform/README.md) lists them.

## What is on disk

Everything is inside the Codex home, `~/.codex` by default:

| Path | Content |
|---|---|
| `sessions`, `archived_sessions` | Links into the mount |
| `fold-fs` | The mount point. Empty and mode `0500` while nothing is mounted |
| `fold-native` | Files that are not folded, as ordinary files |
| `fold-store/objects`, `packs`, `manifests` | The shared pieces and the list of pieces for every file: [Fold V1](fold-v1.md), [Pack V3](pack-v3.md) |
| `fold-store/fs/namespace.json` | Which name belongs to which file |
| `fold-store/fs/sessions/<id>` | A folded file's state, the content added to it, its writable copy |
| `fold-store/enrollment` | Settings and progress of automatic folding |
| `fold-store/fs/status` | Sizes and health for the interfaces |

## Names and identity

`fs/namespace.json` alone decides which path shows which folded file, and only the daemon writes it. Every folded file gets its own id, `file-` and 32 hex digits. Its name changes only through a create, rename or delete on the mount or through CodexFold's own folding. Codex's database is never asked. An earlier version did ask it, and moved folded sessions onto files that Codex had just created.

While the daemon runs, a command that has to change a name leaves a request in `fs/requests` and waits for the daemon's answer.

A name that cannot be proven stays unresolved: it is not mounted, not treated as deleted, and going back to ordinary folders waits until `fs namespace resolve` has settled it.

## Folding a file

1. **Pick.** Ordinary files whose identity, size and time have not changed for the idle period, across at least two rounds. Nobody may be writing: neither through the mount nor outside it (a file lease on Linux, `lsof` on macOS). The free space reserve has to cover the worst case.
2. **Reserve** an id and the path in the record of names, marked pending.
3. **Store.** A child process splits the file. Long JSON strings are good places to cut, but a file without any folds just as well. It then writes the pieces that are new and a manifest, rebuilds the file from the store and compares length and SHA-256.
4. **Switch.** Under the namespace lock, the daemon looks at the original again. If anything changed, or somebody writes, the reservation is dropped and the original stays as it was. Otherwise one write to the record makes the folded file the answer.
5. **Pack.** The round's new pieces go into a pack, and the pack is read back.
6. **Remove the original**, once the whole file has been rebuilt from the packs alone: [retirement](retirement.md). There is no fixed waiting period, because time proves nothing.

Folding and packing run in child processes at low CPU and disk priority (`taskpolicy -c utility`, or `ionice -c3` and `nice 19`) with two threads. The daemon keeps its normal priority because it also serves files. Turning folding off, or running low on space, stops the child, which removes what it wrote. Packing needs every folded file from beginning to end, so deleted files are cleared away before or after it. If it takes longer than five minutes, or the disk is nearly full, clearing goes first and packing starts again later.

A round reads back only what no earlier step has. `service/cache/pack-proof.json` names the files that already matched, and deleting it is always safe. `fs doctor` ignores it and reads everything.

## Reading and writing a folded file

A folded file is an immutable base (a manifest over packed pieces), followed by the content added since.

| Operation | What happens |
|---|---|
| Read | Finds the piece, unpacks its block (256 KiB), returns the bytes. Blocks are cached, and an unchanged file stays in the system's page cache |
| Add to the end | Goes to a separate file behind the base. The caller gets success after the write, and after `fsync` when it asks for one |
| Write inside, or shorten | Writes the visible file out in full, then changes that copy. Never refused, never done halfway |
| Rename, archive | Changes the record of names only |
| Rename over another file | The displaced one keeps its content until its last reader closes it |
| Delete | Takes the name away at once, then removes pieces that no other file uses. A receipt of exact identities lets an interrupted deletion finish or stop, never guess |
| Extended attributes, times, mode | Kept as on an ordinary file |
| Full disk | The write fails with `ENOSPC`, and what was half written is taken back |

## Folding again

What was written to a folded file is folded with the rest of it once it is worth it: a whole writable copy of 1 MB or more, or added content of at least 1 MB and a sixteenth of the file. The usual idle time applies.

CodexFold treats the file as a new one that replaces the old, as when a program renames another file over it. (That file waits for the usual idle time as well.) The present content is folded under a new id, compared with what the old id still reads as, and in one write of `fs/namespace.json` the new id takes the name. If anybody has opened or changed the file by then, the attempt is dropped and the file stays as it was. The old id goes through the ordinary deletion, whose record (some 16 KB) names a path that nobody uses, so it can never hide the file. A writable copy is only linked, not copied, and is kept until a pack is proven to hold the new content. Added content needs room for the whole file for that long.

Changing the old id in place was rejected: its manifest and its data would both have to change while readers use them, and restoring needs the first manifest where it was.

## After a crash

Every change of more than one file is written to a journal first. At start the daemon goes through it before it mounts anything: a step whose result is already the answer is completed, any other is undone. A reservation that never became a folded file is dropped.

An unmounted `fold-fs` stays empty and read-only until a mount that identifies itself as CodexFold is there. When the daemon is killed on Linux, its mount stays behind and answers every request with an error until the next daemon replaces it, so nothing can be written into the empty folder. systemd or launchd restarts the daemon, and on macOS a supervisor puts the mount back. When the mount does not come up on Linux or Windows, the daemon stays and tries again after 1, 2, 4, 8 and then every 10 seconds. After 6 attempts a new process takes over, and after that one every 30. On Windows a mount that was up and is gone also needs a new process, because from then on WinFsp keeps the Ctrl+Break with which the service is asked to end. CodexFold restarts only its own parts, never Codex.

**When macOS does not start the extension, or it never answers**, the supervisor first uses every remedy it has. After nine refusals and at least a minute, or after three attempts of a minute each that macOS left without an answer, it mounts without the extension, through the NFS client of macOS. It does the same when a mount that was made again is as silent as the one before. A mount has to answer for ten minutes before its failures are forgotten, so one that hangs again and again is given up as well. The daemon answers that client on `spare.sock` in its own folder (`internal/nfsmount`), and nothing goes over the network. This is the last resort and never a choice: every write waits for the disk, a rename that must not overwrite is refused, and a daemon that does not answer makes programs wait instead of giving them an error. It is reported for as long as it lasts. The extension is tried again after 1, 2, 4, 8, 16 and then every 30 minutes, read-only and in another folder. Once it works and no program uses the mount, the supervisor goes back to it.

While CodexFold repairs something, it only says that it is recovering. When nothing has worked for five minutes, it says once that the sessions are unavailable, that nothing is lost, and what to do.

## Space

`fold-store/storage-policy.json` holds the limits. By default 5 GiB of the disk stay free, a round may use 16 GiB for temporary files, and the store may grow to 512 GiB. Folding does not start when it could break one of them, and a running fold or pack build stops at half the free space reserve.

Report a saving only for space that is really free again. Originals, loose pieces and old pack generations count until they are gone.

## What did not work

| Idea | Why not |
|---|---|
| Finding identical whole files | Real sessions had none |
| Sharing only common beginnings, hard links, APFS clones | Forks often differ from the first line on, and a shared file cannot be continued separately |
| Restoring a session when it is opened | The opened session takes its full size again, and opening a large one takes long |
| macFUSE or another kernel extension | People would have to lower their Mac's security |
| libfuse on Linux | It names files only by path, so a deleted file that a program still has open needs hidden stand-ins. Its two versions also need a separate build each. The Linux mount speaks the FUSE protocol itself |
| NFS as the usual way on macOS, by ourselves or with FUSE-T | It puts a network filesystem in between, which hides some failures and cannot do every kind of rename. It is only the last resort when macOS does not start the extension |
| FUSE-T's own FSKit backend | It lost bytes in tests |
| FSKit from Go alone | Could not keep the extension and its open files alive reliably |
| Two compressed copies of everything | Costs space and adds states, without a failure it would cover |
| Keeping originals for a fixed number of days | Waiting is not a proof. A full rebuild is |
| Allowing writes only for known Codex versions | It would break with every Codex update, although only bytes matter |
| Storing whole repeated records ([Fold V2](fold-v2.md)) | Made the packs larger on real sessions; stays off by default |

## Numbers behind the format

In July 2026, 57 sessions with 15.5 GB were folded. Storing repeats once left 50 % of the bytes, and compressing the packs halved those again. With the manifests that was 28 % of the original size, the same as in daily use since then. All 57 files came back identical from the packs alone.
