<h1 align="center">
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/mark-dark.svg"><img src="docs/images/mark-light.svg" height="28" align="absmiddle" alt=""></picture>
CodexFold
</h1>

<p align="center"><b>3,111 Codex sessions. 71% less disk space.<br>Open any of them and pick up where you left off.</b></p>

<p align="center">
<a href="https://github.com/jstar0/codexfold/actions/workflows/ci.yml"><img src="https://github.com/jstar0/codexfold/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
<a href="https://github.com/jstar0/codexfold/releases"><img src="https://img.shields.io/github/v/release/jstar0/codexfold?include_prereleases" alt="Release"></a>
<a href="docs/platform-status.md"><img src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%2026%2B%20%7C%20Windows%2011-59636e" alt="Platform: Linux, macOS 26 or later and Windows 11"></a>
<a href="LICENSE"><img src="https://img.shields.io/github/license/jstar0/codexfold" alt="License: Apache-2.0"></a>
</p>

<p align="center">
<a href="https://codexfold.jstar0.com">Homepage</a> &nbsp;·&nbsp;
<a href="#install">Install</a> &nbsp;·&nbsp;
<a href="docs/README.md">Docs</a> &nbsp;·&nbsp;
<a href="docs/platform-status.md">Platform status</a> &nbsp;·&nbsp;
<a href="README.zh-CN.md">简体中文</a>
</p>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/saved-dark.svg">
<img src="docs/images/saved-light.svg" width="100%" alt="53.5 GB before, 15.3 GB now, 71% less">
</picture>

<p align="center"><sub>Measured on one Mac: 53.5 GB before, 15.3 GB folded.</sub></p>

## Keep working without unpacking

Codex compresses a session into an archive after a week without use. To continue it, Codex has to decompress the entire file first. A session folded by CodexFold stays readable and writable: only the part being read is unpacked, new messages go behind it, and the space stays saved.

<table>
<tr><th></th><th align="left">Codex’s own compression</th><th align="left">CodexFold</th></tr>
<tr>
<td>Left alone</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/idle-codex-dark.svg"><img src="docs/images/idle-codex-light.svg" width="312" alt=""></picture><br>18.2 GB</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/idle-codexfold-dark.svg"><img src="docs/images/idle-codexfold-light.svg" width="312" alt=""></picture><br><b>12.5 GB</b></td>
</tr>
<tr>
<td>Continued</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/continued-codex-dark.svg"><img src="docs/images/continued-codex-light.svg" width="312" alt=""></picture><br>Unpacked in full, back to its original size</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/continued-codexfold-dark.svg"><img src="docs/images/continued-codexfold-light.svg" width="312" alt=""></picture><br><b>Stays folded, new messages go behind it</b></td>
</tr>
<tr><td>Starts saving after</td><td>A week idle</td><td><b>An hour idle</b></td></tr>
<tr><td>What sessions have in common</td><td>Stored in every one</td><td><b>Stored once</b></td></tr>
</table>

<sub>The same 3,280 idle sessions, 52.1 GB in all, stored both ways on November 2, 2026. The more your sessions have in common, the more you save, and forks and subagents share the most. You can <a href="docs/command-line.md#see-how-much-repeats">scan your own sessions</a> first, which changes nothing.</sub>

## Speed and overhead

<table>
<tr><th></th><th align="left">Ordinary file</th><th align="left">Folded session</th></tr>
<tr><td>Open the session file</td><td nowrap>0.1 ms</td><td nowrap>0.8 ms</td></tr>
<tr><td>Read all 100 MB for the first time</td><td nowrap>0.02 s</td><td nowrap>0.1–0.2 s</td></tr>
<tr><td>Read it again</td><td nowrap>0.007 s</td><td nowrap>0.007 s</td></tr>
</table>

The background service uses about 420 MB of memory, or about 530 MB on macOS with the app and its extension. When nothing is being folded, it takes 5% of one CPU core. Folding touches only idle sessions, runs at low priority on two cores at most, and stops before the disk fills up. [What happens on a full disk](docs/data-safety.md)

<sub>Measured on an M4 Pro with 2,765 sessions. <a href="docs/performance.md">How it was measured, and how fast writing is</a></sub>

## How it works

<div align="center"><video src="https://github.com/user-attachments/assets/b7901c2b-71ac-4176-b1a4-6e8816d3f9dc" controls></video></div>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/how-dark.svg">
<img src="docs/images/how-light.svg" width="100%" alt="Three sessions share the same pieces, each piece is stored once, and a continued session gets its new messages at the end">
</picture>

1. The same instructions, code and tool output are stored again in session after session.
2. After an idle hour, each piece is kept once. The old copy goes only after the whole file has been rebuilt byte for byte.
3. Opening a session unpacks only the part being read. New messages are added behind it as they are, and what is folded stays folded.

CodexFold runs a small filesystem on your computer that provides Codex’s session folders. The paths stay the same, and Codex needs no new settings. It does not depend on Codex’s log format and makes no network calls. [How it works](docs/how-it-works.md) · [How your data stays safe](docs/data-safety.md)

<p align="center">
<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/app-en-dark.webp">
<img src="docs/images/app-en-light.webp" width="680" alt="The CodexFold window on macOS: 46.26 GB saved, and the switch for automatic folding">
</picture>
<br><sub>The App counts the whole session folders, including files that are not folded yet. Turn automatic folding on or off anytime; folded sessions stay usable either way.</sub>
</p>

## Install

**Upgrading from an earlier preview?** A compressed session could be lost on Linux and macOS, and a folded file could become unreadable after restart on any system. Read the [v0.6.0-beta.4 update and recovery notes](docs/releases/v0.6.0-beta.4.md) before you continue.

<table>
<tr><td nowrap><b>Linux</b></td><td>Download and install, with a tray icon and window. Tested on Ubuntu 22.04, 24.04 and 26.04, Fedora 45 and Arch Linux</td><td nowrap><a href="docs/install.md#linux">Install</a></td></tr>
<tr><td nowrap><b>macOS 26 or later</b></td><td><a href="https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip">Universal Mac app</a>, signed and notarized. Install from Terminal without a developer account</td><td nowrap><a href="docs/install.md#macos">Install</a></td></tr>
<tr><td nowrap><b>Windows</b></td><td>Download one file and install, with a tray icon and window. Tested on Windows 11</td><td nowrap><a href="docs/install.md#windows">Install</a></td></tr>
</table>

This is a preview, so back up `~/.codex` first. To stop using it, three commands, or uninstalling it on Windows, write every file back in full and leave ordinary folders: [Turn off CodexFold](docs/turn-off.md)

## More

[All documentation](docs/README.md) · [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

<sub>CodexFold is an independent community project, not affiliated with or endorsed by OpenAI. Apache-2.0. On Windows it uses <a href="https://github.com/winfsp/winfsp">WinFsp - Windows File System Proxy</a>, Copyright (C) Bill Zissimopoulos.</sub>
