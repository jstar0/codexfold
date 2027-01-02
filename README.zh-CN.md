<h1 align="center">
<picture><source media="(prefers-color-scheme: dark)" srcset="docs/images/mark-dark.svg"><img src="docs/images/mark-light.svg" height="28" align="absmiddle" alt=""></picture>
CodexFold
</h1>

<p align="center"><b>3,111 段 Codex 会话，少占了 71% 的空间。<br>每一段都能照常打开，接着聊。</b></p>

<p align="center">
<a href="https://github.com/jstar0/codexfold/actions/workflows/ci.yml"><img src="https://github.com/jstar0/codexfold/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
<a href="https://github.com/jstar0/codexfold/releases"><img src="https://img.shields.io/github/v/release/jstar0/codexfold?include_prereleases" alt="版本"></a>
<a href="docs/platform-status.zh-CN.md"><img src="https://img.shields.io/badge/platform-Linux%20%7C%20macOS%2026%2B%20%7C%20Windows%2011-59636e" alt="平台：Linux、macOS 26 及以上和 Windows 11"></a>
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

<p align="center"><sub>在一台 Mac 上实测：原来 53.5 GB，折好后 15.3 GB。</sub></p>

## 折好了，照样用

Codex 会把闲置一周的会话压缩归档，想接着聊，得先把整个文件解压出来。CodexFold 折好的会话随时能读能写：读到哪里就解开哪里，新内容接在后面，省下的空间还在。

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

<sub>把同一批 3,280 段闲置会话（共 52.1 GB）分别用两种方式存，2026 年 11 月 2 日测量。会话之间重复越多省得越多，分叉和子代理最明显。可以先<a href="docs/command-line.zh-CN.md#看看有多少重复">扫描自己的会话</a>看有多少重复，只读不改。</sub>

## 速度和开销

<table>
<tr><th></th><th align="left">普通文件</th><th align="left">折好的会话</th></tr>
<tr><td>打开会话文件</td><td nowrap>0.1 毫秒</td><td nowrap>0.8 毫秒</td></tr>
<tr><td>第一次读完 100 MB</td><td nowrap>0.02 秒</td><td nowrap>0.1–0.2 秒</td></tr>
<tr><td>再读一次</td><td nowrap>0.007 秒</td><td nowrap>0.007 秒</td></tr>
</table>

后台服务常驻约 420 MB 内存，macOS 加上 App 和扩展共约 530 MB。没有折叠任务时，CPU 占一个核心的 5%。折叠只挑闲置的会话，用低优先级，最多占两个核心，磁盘快满就停。[磁盘写满后会怎样](docs/data-safety.zh-CN.md)

<sub>在 M4 Pro 上管理 2,765 段会话时测得。<a href="docs/performance.zh-CN.md">怎么测的，写入有多快</a></sub>

## 怎么做到的

<div align="center"><video src="https://github.com/user-attachments/assets/e0d0fb8a-7cf1-4328-b83c-db6d56002d02" controls></video></div>

<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/how-dark.svg">
<img src="docs/images/how-light.svg" width="100%" alt="三段会话里有同样的内容，每块只存一份，接着聊的新内容接在最后">
</picture>

1. 同样的指令、代码和工具输出，在很多段会话里各存了一遍。
2. 闲置一小时后，相同的内容只留一份。整份还原过一遍，一个字节都不差，才删旧副本。
3. 打开时要哪段就解开哪段。接着聊，新内容按原样接在后面，折好的部分不动。

CodexFold 在本机运行一个小型文件系统，Codex 的会话文件夹由它提供，路径不变，也不用改 Codex 的设置。它不依赖 Codex 的日志格式，也不联网。[工作原理](docs/how-it-works.zh-CN.md) · [怎么保证不丢数据](docs/data-safety.zh-CN.md)

<p align="center">
<picture>
<source media="(prefers-color-scheme: dark)" srcset="docs/images/app-zh-CN-dark.webp">
<img src="docs/images/app-zh-CN-light.webp" width="680" alt="macOS 上的 CodexFold 窗口：已节省 46.26 GB，下面是自动折叠的开关">
</picture>
<br><sub>App 算的是整个会话文件夹，还没折叠的文件也在内。自动折叠随时能开能关，折好的会话照样能用。</sub>
</p>

## 安装

**从早期版本升级？** 在 Linux 和 macOS 上，旧版可能丢失 Codex 压缩过的会话。所有系统上还可能遇到一个罕见问题，重启后读不出某个折叠文件。请先看 [v0.6.0-beta.4 的升级与恢复说明](docs/releases/v0.6.0-beta.4.md)。

<table>
<tr><td nowrap><b>Linux</b></td><td>下载就能装，有托盘和窗口，在 Ubuntu 22.04、24.04、26.04、Fedora 45 和 Arch Linux 上测过</td><td nowrap><a href="docs/install.zh-CN.md#linux">安装</a></td></tr>
<tr><td nowrap><b>macOS 26 及以上</b></td><td><a href="https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip">下载通用版</a>，已签名并通过 Apple 公证。用终端安装，无需开发者账号</td><td nowrap><a href="docs/install.zh-CN.md#macos">安装</a></td></tr>
<tr><td nowrap><b>Windows</b></td><td>下载一个文件就能装，有托盘和窗口，在 Windows 11 上测过</td><td nowrap><a href="docs/install.zh-CN.md#windows">安装</a></td></tr>
</table>

现在是预览版，第一次用之前先备份 `~/.codex`。不想用了，三条命令（Windows 上直接卸载）把每个文件完整写回，变回普通文件夹：[停用 CodexFold](docs/turn-off.zh-CN.md)

## 更多

[全部文档](docs/README.zh-CN.md) · [更新记录](CHANGELOG.md) · [参与贡献](CONTRIBUTING.md) · [安全](SECURITY.md)

<sub>CodexFold 是独立的社区项目，与 OpenAI 没有关联，也未获其认可。Apache-2.0 许可。Windows 版使用了 <a href="https://github.com/winfsp/winfsp">WinFsp - Windows File System Proxy</a>，Copyright (C) Bill Zissimopoulos。</sub>
