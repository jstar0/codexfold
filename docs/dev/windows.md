# The mount on Windows

What is different from the other systems, and why. What has been tested is in [Platform status](../platform-status.md#windows).

## Why WinFsp needs a setting

Before it resumes a session, Codex asks Windows for the real path of the file (`GetFinalPathNameByHandle`). Windows only knows that path when the mount is registered with its Mount Manager. An ordinary WinFsp folder mount is not: files read correctly, but the question fails with error 1005 and Codex refuses to resume.

Only administrators may register a mount. WinFsp can do it for others when `MountUseMountmgrFromFSD` is 1. WinFsp describes this setting as a way around the administrator requirement and does not recommend it for general use. The installation therefore says what it is about to change and lets Windows ask for permission. Before it does, it writes the old value to `HKLM\SOFTWARE\CodexFold`, and turning CodexFold off puts that back. A setting that was on already, or that somebody changed since, stays as it is. So does one that somebody else on the computer still needs: everybody who uses CodexFold has a task of their own in the Task Scheduler, named after their user ID, and the part that runs as administrator looks for those of others. An installation that fails puts the setting back too.

WinFsp then writes a device name into the mount point. Windows drops such a mount from its records as soon as any program lists the volumes of the computer. CodexFold therefore replaces the device name with the volume name that Windows gave the mount.

## What differs from other systems

- Windows does not let a folder be renamed while a file in it is open, and does not replace a file that someone has open, unless both sides allow it. `internal/replacefile` replaces and reads the state files in the way that does.
- Exact deletion identifies a file by its NTFS file ID, which includes a sequence number, and its creation time, under the proof name `windows-ntfs-file-id-creation-time-v1`. A file with named streams is kept. On other filesystems deletion refuses and keeps the data.
- Windows cannot flush a folder to disk. Files are flushed and replacements are written through, but what a power loss does to the names of new files is untested.
- A service that ends while it reads through its own mount cannot go away: the read waits for the mount, and the mount for the service. Until then every program that asks Windows about its volumes hangs, not only Codex. The service therefore answers its regular checks without going through the mount, and `codexfold-service.exe` removes the mount of a service that is stuck this way, also one left by an earlier start. Nothing does that for `fs serve` started by hand.
- Windows cannot cancel a request that WinFsp has handed to the service, so whoever reads from the mount of a service that hangs hangs too and cannot be ended. The service therefore also answers on a named pipe that only its user can open, and `fs service status` asks there before it touches the mount.
- `codexfold-service.exe` ends a service that hangs, with the same rules as the small process that does it on Linux. It asks the pipe first, and then lets `codexfold.exe fs look` ask the mount, because that one may get stuck. Windows does not tell an ordinary program who has a file open in a mount, so the service writes the process numbers into shared memory that only its user can read.
- A program that runs cannot be replaced, only moved aside. An update stops the service first and then replaces `codexfold-service.exe` in one step, because the Task Scheduler starts that one and nothing could put it back.
- Windows 11 runs programs without a window on slow processor cores to save power. That made opening a folded file four times slower (1.9 instead of 0.5 ms), so the threads that answer file operations ask for full speed. Folding does not, and keeps giving way.
- Codex's folders are linked with junctions, which need no special rights.
- Go does not report the change time of a file on Windows. `storage.Lstat` asks for it, so the caches that depend on it work as on the other systems. Any code that compares file times has to use it instead of `os.Lstat`.

## The setup

`scripts/build-windows-setup.sh` builds one file with the three programs and the unmodified installer of WinFsp. `cmd/codexfold-setup` unpacks them for the person who runs it and opens the window, which turns CodexFold on as on Linux. To update and remove, it calls the ordinary commands. Only installing WinFsp, changing its setting and undoing both run with administrator rights. What was changed is written to `HKLM\SOFTWARE\CodexFold` first.

The license of WinFsp allows this for open source programs that name it and its author and link to it, in the interface and in the documentation for users. Keep both when you change the setup window or [Install](../install.md#windows).

## Signing

Nothing is signed yet. Windows then says "Windows protected your PC", and every new version starts without a reputation. Smart App Control, where it is on, blocks such a file without a choice. [A signature helps because its reputation carries over to the next version](https://learn.microsoft.com/windows/apps/package-and-deploy/smartscreen-reputation), but a new certificate starts with a warning too.

[SignPath Foundation](https://signpath.org/) signs open source projects for free, with a certificate in its own name. The maintainer has to apply:

1. Turn on multi-factor authentication on GitHub for everyone who can push, which [its terms](https://signpath.org/terms) require.
2. Publish a release with the unsigned setup. The project has to be released already in the form that is to be signed.
3. Add a page about the signing policy to the documentation, with the wording from the terms, who may commit, who reviews and who approves a signature, and that CodexFold sends no data anywhere.
4. Apply on [signpath.org](https://signpath.org/), with the repository, the license and that page.
5. After it is accepted, connect the repository as its guide for GitHub Actions describes, and add the token it gives to the secrets of the repository.
6. Let the release workflow sign twice: first `codexfold.exe`, `codexfold-service.exe` and `codexfold-app.exe`, then the setup built from them. `build-windows-setup.sh` takes a folder with signed programs as its last argument for this. Somebody approves every signature by hand.

The paid way is [Azure Artifact Signing](https://azure.microsoft.com/pricing/details/artifact-signing/), with a certificate in the name of the maintainer.
