<h1 align="center">
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/mark-dark.svg"><img src="docs/images/mark-light.svg" height="28" align="absmiddle" alt=""></picture>
CodexFold
</h1>

<p align="center"><b>Codex 会话少占 71% 的磁盘，<br>折好了也能直接打开、接着聊。</b></p>

<p align="center">
<a href="https://github.com/jstar0/codexfold/actions/workflows/ci.yml"><img src="https://github.com/jstar0/codexfold/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
<a href="https://github.com/jstar0/codexfold/releases"><img src="https://img.shields.io/github/v/release/jstar0/codexfold?include_prereleases" alt="版本"></a>
<a href="docs/platform-status.zh-CN.md"><img src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%2027-59636e" alt="平台：Linux 和 macOS 27"></a>
<a href="LICENSE"><img src="https://img.shields.io/github/license/jstar0/codexfold" alt="许可：Apache-2.0"></a>
</p>

<p align="center">
<a href="https://codexfold.jstar0.com/zh-cn/">主页</a> &nbsp;·&nbsp;
<a href="#安装">安装</a> &nbsp;·&nbsp;
<a href="docs/README.zh-CN.md">文档</a> &nbsp;·&nbsp;
<a href="docs/platform-status.zh-CN.md">平台状态</a> &nbsp;·&nbsp;
<a href="README.md">English</a>
</p>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/saved-dark.svg">
<img src="docs/images/saved-light.svg" width="100%" alt="原来 53.5 GB，现在 15.3 GB，少了 71%">
</picture>

<p align="center"><sub>同一台 Mac 上的 3,111 段会话：原来 53.5 GB，现在 15.3 GB，按比例画。</sub></p>

## 折好了，照样用

压缩是收起来，接着聊之前得先整份解开。CodexFold 折好的会话还在原来的路径上，Codex 直接读、直接写。

<table>
<tr><th></th><th align="left">Codex 自带的压缩</th><th align="left">CodexFold</th></tr>
<tr>
<td nowrap>放着不动</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/idle-codex-dark.svg"><img src="docs/images/idle-codex-light.svg" width="312" alt=""></picture><br>18.2 GB</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/idle-codexfold-dark.svg"><img src="docs/images/idle-codexfold-light.svg" width="312" alt=""></picture><br><b>12.5 GB</b></td>
</tr>
<tr>
<td nowrap>接着聊</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/continued-codex-dark.svg"><img src="docs/images/continued-codex-light.svg" width="312" alt=""></picture><br>先整份解压，变回原来大小</td>
<td><picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/continued-codexfold-dark.svg"><img src="docs/images/continued-codexfold-light.svg" width="312" alt=""></picture><br><b>折着写，新内容接在后面</b></td>
</tr>
<tr><td>多久开始省</td><td>闲置一周</td><td><b>闲置一小时</b></td></tr>
<tr><td>不同会话里的重复</td><td>每份都存</td><td><b>只存一份</b></td></tr>
</table>

<sub>同样 3,280 段会话，原来 52.1 GB，2026 年 11 月 2 日测量。会话之间重复越多省得越多，分叉和子代理最明显。</sub>

## 速度和开销

平时感觉不到它在运行。折叠只挑闲置的会话，用低优先级，最多占两个核心，磁盘快满就停。

| | |
|---|---|
| 打开一段会话 | 约 1 毫秒 |
| 读完 100 MB 的会话 | 第一次 0.1–0.2 秒，之后和普通文件一样快 |
| 内存 | 约 420 MB，macOS 的 App 和扩展另占约 110 MB |
| 平时的 CPU | 一个核心的 5% |

<sub>在 M4 Pro 上管理 2,765 段会话时测得。<a href="docs/performance.zh-CN.md">怎么测的，和普通文件差多少</a></sub>

## 怎么做到的

<div align="center"><video src="https://github.com/user-attachments/assets/022e2f1e-e204-4d48-91a4-bd3c23b9e009" controls></video></div>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/how-dark.svg">
<img src="docs/images/how-light.svg" width="100%" alt="三段会话里有同样的内容，每块只存一份，接着聊的新内容接在最后">
</picture>

1. 每段会话都存着同样的内容。
2. 闲置一小时后，相同的内容只留一份。整份还原过一遍，一个字节都不差，才删旧副本。
3. 打开时要哪段就解开哪段。接着聊，新内容接在后面，折好的部分不动。

它只看字节，不管文件是什么格式，所以 Codex 更新了也照样能折。全程在本机，不联网。[工作原理](docs/how-it-works.zh-CN.md) · [怎么保证不丢数据](docs/data-safety.zh-CN.md)

<p align="center">
<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/app-zh-CN-dark.webp">
<img src="docs/images/app-zh-CN-light.webp" width="640" alt="macOS 上的 CodexFold 窗口：已节省 46.26 GB，下面是自动折叠的开关">
</picture>
</p>

## 安装

| | | |
|---|---|---|
| **Linux** | 下载就能装，在 Ubuntu 22.04、24.04、26.04 上测过 | [安装](docs/install.zh-CN.md#linux) |
| **macOS 27** | 原生 App，从源码编译，需要付费的 Apple 开发者账号 | [编译和安装](docs/install.zh-CN.md#macos) |
| **Windows** | 用命令行折叠和还原文件，Codex 还不能直接读折好的会话 | [命令行](docs/command-line.zh-CN.md) |

现在是预览版，第一次用之前先备份 `~/.codex`。不想用了，三条命令把每个文件完整写回，变回普通文件夹：[停用 CodexFold](docs/turn-off.zh-CN.md)

## 更多

[全部文档](docs/README.zh-CN.md) · [更新记录](CHANGELOG.md) · [参与贡献](CONTRIBUTING.md) · [安全](SECURITY.md)

<sub>CodexFold 是独立的社区项目，与 OpenAI 没有关联，也未获其认可。Apache-2.0 许可。</sub>
