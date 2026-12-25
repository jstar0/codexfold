# Platform status

[简体中文](platform-status.zh-CN.md) · [All documentation](README.md)

Every platform is still a preview. This page says what has been tested on each system and what has not. Back up `~/.codex` before you start.

| | What works | How to install |
|---|---|---|
| **Linux** | Folded sessions are read and written in place. Tray icon and window | Download |
| **macOS 27** | Folded sessions are read and written in place. Menu bar and window | Build from source, with a paid Apple developer account |
| **Windows** | Command line only. Codex cannot read folded sessions yet | Download |

## Linux

**Tested on every change**: CI installs the program that a release would ship on Ubuntu 22.04, 24.04 (arm64) and 26.04. It folds files, appends to them, overwrites and truncates them, kills the service and turns CodexFold off, and compares whole files after every step. The real Codex CLI continues its session throughout, with a local program standing in for the model.

**Tested once on December 25, 2026**: v0.6.0-beta.1 with generated files in an Ubuntu 24.04 (arm64) virtual machine.

| | Result |
|---|---|
| Updating from v0.5.0-beta.1 | Works, files unchanged |
| Power cut while writing | Everything already on the disk is there, and no line is broken |
| Restarting the system | The service comes back by itself, files unchanged |
| Less than 5 GB free | Folding does not start, and continues by itself once there is room |
| Writing to a full disk | The write fails, and what was there is unchanged |
| Stopping the service, copying `~/.codex` and putting it back | Files unchanged |
| Turning off and removing | Every file is an ordinary file again, unchanged |

**The tray icon and window**: CI opens the real window on Ubuntu 22.04 and 26.04, and installs and removes the app. It was also used by hand on Ubuntu 26.04 with GNOME, in light and dark, with large text, in English and Chinese.

**Not tested**: everyday use over a long time, KDE and other desktops, a power cut on a physical machine, the Codex desktop app and editor extensions, distributions other than Ubuntu and Debian, Btrfs and XFS.

## macOS

**Tested**: the maintainer uses CodexFold every day on a Mac with 2,765 sessions in it, with both the Codex desktop app and the CLI. It has been through restarts, crashes and many updates. For the speed, see [Speed and overhead](performance.md).

**Not tested**: a first installation on another Mac, the complete set of failure tests with the latest version, turning off and removing the whole App, and Macs with Intel chips.

## Windows

The commands are tested on every change. The tray icon and window are written too, and CI opens them on Windows 11 and Windows Server 2025. They will be in the download once Codex can read folded sessions on Windows. The first preview with a mount ended with v0.5.0-beta.1 and has been removed.

Would you like to close one of these gaps? Start [here](../platform/README.md).
