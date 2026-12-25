# CodexFold

[English](README.md) · 简体中文

Codex 会把每段会话完整记成日志。同样的指令、同样的文件、同样的工具输出，会在一份又一份日志里反复出现。CodexFold 让重复的内容只占一份空间，Codex 仍然在原来的路径上读到每一个文件，一个字节都不差。

> CodexFold 是独立的社区项目，与 OpenAI 没有关联，也未获其认可。

## 能省多少

在维护者的 Mac 上，已折叠的 3,111 段会话原本有 53.5 GB，存下来只要 15.3 GB，少了 71%。Codex 会话目录里的全部内容，连同还没折叠的文件和副本，一共 76.4 GB，实际占用 30.1 GB 磁盘。同一段会话即使还有一份压缩或归档的副本，也只算一次（2026 年 12 月 23 日）。

Codex 自己会压缩闲置一周的会话。CodexFold 还能找出不同会话之间相同的内容，所以省得更多。同样 3,280 段闲置会话（2026 年 11 月 2 日测量）：

| | 大小 |
|---|---|
| 原始日志 | 52.1 GB |
| Codex 压缩后 | 18.2 GB |
| CodexFold 存储 | 12.5 GB |

具体能省多少，取决于你的会话有多少重复。分叉会话和子代理的重复最多。

## 怎么做到的

CodexFold 在本机运行一个小型文件系统，把 Codex 的会话目录放在上面。Codex 照常读写原来的路径。一小时没动过的文件会在后台被拆分、核对，再去掉重复部分存起来。

- **文件就是字节。** CodexFold 不看文件名、格式和内容，也不读 Codex 的数据库来做判断。没见过的格式也照样折叠，所以 Codex 更新时，CodexFold 不用跟着更新。
- **先证明能还原，再删旧副本。** 只有存下来的内容重建出了完整文件，长度和 SHA-256 都一致，旧副本才会被清掉。
- **写在哪里就是哪里。** 新的对话接在已折叠的部分后面，打开旧会话不会让它重新展开。
- **数据不出本机。** 不联网，不收集遥测，不上传，也不调用模型。

打开一段折叠过的会话约 2 毫秒，再读出开头 64 KiB 约 1 毫秒（20–200 MB 的会话，在 M4 Pro Mac 上测得）。

## 安装

CodexFold 还是预览版。第一次使用前，请先备份 `~/.codex`。

### Linux

需要 systemd 用户会话和 FUSE3（`sudo apt install fuse3`）。已在 Ubuntu 22.04、24.04 和 26.04 上测试。

从 [Releases](https://github.com/jstar0/codexfold/releases) 下载 Linux 压缩包，把里面的 `codexfold` 放到一个固定的、在 `PATH` 里的文件夹，比如 `~/.local/bin`。

也可以用 Go 自己编译：

```bash
sudo apt install fuse3 libfuse3-dev gcc    # Fedora：fuse3 fuse3-devel gcc
CGO_ENABLED=1 go install -tags "fuse fuse3" github.com/jstar0/codexfold/cmd/codexfold@main
```

关闭 Codex，然后运行：

```bash
codexfold fs service install --apply --canonical-namespace
codexfold fs namespace activate --apply
```

### macOS

需要 macOS 27、Xcode 27 和 Go 1.26。苹果只允许付费的 Apple Developer Program 成员签名文件系统扩展，所以自己编译需要一个付费账号，并且已在 Xcode 里登录。

```bash
git clone https://github.com/jstar0/codexfold && cd codexfold
./scripts/build-macos.sh
```

脚本最后会给出安装命令，照着运行。如果系统提示，请在**系统设置 > 通用 > 登录项与扩展**里打开 CodexFold。然后关闭 Codex，运行：

```bash
"$HOME/Library/Application Support/CodexFold/codexfold" fs namespace activate --apply
```

菜单栏里可以看到省下的空间和自动折叠的开关，有事要处理时也会在这里提醒。折叠设置、历史记录和运行状态在主窗口里。

### Windows

Windows 暂时没有挂载，可以用下面的命令行。

第一个 Windows 预览版到 v0.5.0-beta.1 为止。如果你正在用它，请先用这个版本按[它的指南](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md)恢复成普通文件夹，再安装更新的版本。

### 不挂载，只用命令行

分析、折叠和还原命令在各个平台上都能直接处理普通文件。最新预览版提供了压缩包，也可以用 Go 安装：

```bash
go install github.com/jstar0/codexfold/cmd/codexfold@main
```

用法见[命令行说明](docs/command-line.md)。

## 停用

先关闭 Codex。第一条命令会把每个折叠过的文件完整写回，磁盘需要放得下原始大小。在 macOS 上，先运行 `cd "$HOME/Library/Application Support/CodexFold"` 进到安装目录，再把 `codexfold` 写成 `./codexfold`。

```bash
codexfold fs restore-all --apply
codexfold fs service stop --apply
codexfold fs namespace deactivate --apply
```

之后会话目录就恢复成普通文件夹。Codex 在启用期间记下的路径仍然有效。

## 折叠其他目录

CodexFold 默认折叠 `sessions` 和 `archived_sessions`。如果 Codex 以后换了目录，把所有要折叠的目录写进 `~/.codex/.codexfold-roots.json`：

```json
{"roots": [{"name": "sessions"}, {"name": "archived_sessions", "archived": true}]}
```

## 目前的限制

- 各个平台都还是预览版。[平台状态](docs/platform-status.md)列出了哪些测过、哪些没测过。
- macOS 还没有经过公证、可以直接下载的 App。
- Windows 上只有命令行，没有挂载。
- Codex App 的存储页面会跳过链接目录，所以启用期间它不统计会话占用的空间。

## 文档

[更新日志](CHANGELOG.md) · [架构](docs/design.md) · [命令行](docs/command-line.md) · [平台状态](docs/platform-status.md) · [参与贡献](CONTRIBUTING.md) · [安全](SECURITY.md)
