<h1 align="center">
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/mark-dark.svg"><img src="docs/images/mark-light.svg" height="28" align="absmiddle" alt=""></picture>
CodexFold
</h1>

<p align="center"><b>71% less disk space for Codex sessions,<br>and every one still opens and continues as usual.</b></p>

<p align="center">
<a href="https://github.com/jstar0/codexfold/actions/workflows/ci.yml"><img src="https://github.com/jstar0/codexfold/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
<a href="https://github.com/jstar0/codexfold/releases"><img src="https://img.shields.io/github/v/release/jstar0/codexfold?include_prereleases" alt="Release"></a>
<a href="docs/platform-status.md"><img src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%2027-59636e" alt="Platform: Linux and macOS 27"></a>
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

<p align="center"><sub>3,111 sessions on one Mac: 53.5 GB before, 15.3 GB now, drawn to scale.</sub></p>

## Folded, and still in use

Compression puts a session away, and all of it has to be unpacked before you can continue. A folded session stays at its usual path, where Codex reads and writes it directly.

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
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/continued-codexfold-dark.svg"><img src="docs/images/continued-codexfold-light.svg" width="312" alt=""></picture><br><b>Stays folded, new turns go behind it</b></td>
</tr>
<tr><td>Starts saving after</td><td>A week idle</td><td><b>An hour idle</b></td></tr>
<tr><td>What sessions have in common</td><td>Stored in every one</td><td><b>Stored once</b></td></tr>
</table>

<sub>The same 3,280 sessions, 52.1 GB before, November 2, 2026. The more your sessions repeat, the more you save. Forks and subagents repeat the most.</sub>

## Speed and overhead

You will not notice it running. It folds only idle sessions, at low priority, on two cores at most, and stops before the disk fills up.

| | |
|---|---|
| Open a session | About 1 ms |
| Read a 100 MB session | 0.1–0.2 s the first time, then as fast as an ordinary file |
| Memory | About 420 MB, plus about 110 MB for the macOS app and extension |
| CPU when not folding | 5% of one core |

<sub>Measured on an M4 Pro with 2,765 sessions. <a href="docs/performance.md">How it was measured, and how ordinary files compare</a></sub>

## How it works

<div align="center"><video src="https://github.com/user-attachments/assets/18782205-98ed-4d57-8e33-1bd1a686f0ac" controls></video></div>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/how-dark.svg">
<img src="docs/images/how-light.svg" width="100%" alt="Three sessions share the same pieces, each piece is stored once, and a continued session gets its new turn at the end">
</picture>

1. Every session stores the same content again.
2. After an idle hour, each piece is kept once. The old copy goes only after the whole file has been rebuilt byte for byte.
3. Opening a session unpacks only the part being read. New turns go behind it, and what is folded stays folded.

It sees only bytes, never a format, so a Codex update does not get in its way. Everything stays on your computer, with no network calls. [How it works](docs/how-it-works.md) · [How your data stays safe](docs/data-safety.md)

<p align="center">
<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/app-en-dark.webp">
<img src="docs/images/app-en-light.webp" width="640" alt="The CodexFold window on macOS: 46.26 GB saved, and the switch for automatic folding">
</picture>
</p>

## Install

| | | |
|---|---|---|
| **Linux** | Download and install, tested on Ubuntu 22.04, 24.04 and 26.04 | [Install](docs/install.md#linux) |
| **macOS 27** | A native app, built from source with a paid Apple developer account | [Build and install](docs/install.md#macos) |
| **Windows** | Fold and restore files on the command line. Codex cannot read folded sessions there yet | [Command line](docs/command-line.md) |

This is a preview, so back up `~/.codex` first. To stop using it, three commands write every file back in full and leave ordinary folders: [Turn off CodexFold](docs/turn-off.md)

## More

[All documents](docs/README.md) · [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

<sub>CodexFold is an independent community project, not affiliated with or endorsed by OpenAI. Apache-2.0.</sub>
