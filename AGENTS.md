# Working on CodexFold

CodexFold stores people's original session files. A wrong byte is worse than a missing feature. These rules hold for everyone who changes the code, and for their agents. How you work is up to you.

## Shared code decides, adapters connect

- **Shared code:** bytes, folding, default settings, states, numbers, commands and file formats. Each lives once and behaves the same on macOS, Linux and Windows.
- **An adapter** connects that code to one system, in `platform/` and in files such as `*_linux.go`. Only this may differ:

| May differ | Examples |
|---|---|
| The mount | FSKit, FUSE3 |
| The background service | launchd, systemd |
| Installing and permissions | a signed App, a package |
| Links, locks and durable writes | the system calls, never the guarantee |
| The look of windows and tray, and system names | native controls |

Ask in an issue before anything else differs.

- **Doing less is fine, doing something else is not.** List what an adapter lacks in [platform status](docs/platform-status.md) and leave it out of the interface. A new setting, feature or default starts as an issue and lands in shared code for every platform.
- **Interfaces say the same thing.** They use the information, order and wording of the macOS App (`platform/darwin/fskit/Host/Localization.swift`), in English and Chinese, with native controls. Numbers come from the service; an interface never computes its own. A platform without an interface is complete.
- **A file is only bytes.** Never decide from a file's name, format or contents, or from Codex's database.
- **Defaults are set once, in shared code.** An installer or interface passes on what the user chose and nothing else.

## Pull requests

- One change each. A change to shared code comes on its own, before the adapter work that needs it.
- A new adapter arrives in steps that each work and are tested: the mount, the service, installing and going back to ordinary files, the interface.
- Say what you ran and on which system. CI cannot test restarts, power loss or Codex itself: run those on a real machine, or write "untested" in platform status and the release notes.

## Before merging

- CI tests a platform's mount by really installing, folding, writing, crashing and uninstalling, with whole files compared at each step. `scripts/test-linux-install.sh` is the model. Only macOS is exempt: its extension needs a signed App, so the maintainer tests it on a Mac.
- CI runs whole packages on every platform, never tests picked by name. A test that cannot run somewhere calls `t.Skip` with the reason. Windows leaves out the packages that only serve a mount.
- The other commands are in [CONTRIBUTING.md](CONTRIBUTING.md).

## Windows

Windows has the commands that work on ordinary files, and no mount. The first adapter ended with `v0.5.0-beta.1` because it had its own defaults, numbers and wording, and CI never mounted it. A new one starts from these rules, not from that code.
