# 安装和更新

[English](install.md) · [全部文档](README.zh-CN.md)

CodexFold 在本机运行一个小型文件系统，Codex 的会话文件夹由它提供。装好以后，`~/.codex/sessions` 和 `~/.codex/archived_sessions` 会变成指向它的链接，路径不变，Codex 照常用。闲置满一小时的会话会自动折起来。

现在是预览版，先备份 `~/.codex`。

## Linux

在 Ubuntu 22.04、24.04 和 26.04 上测过。需要 systemd 用户会话和 FUSE3。

1. 装上 FUSE3。

   ```bash
   sudo apt install fuse3
   ```

   v0.6.0-beta.1 和更早的版本还需要 `lsof`，没装就一直不折：`sudo apt install lsof`。

2. 从 [Releases](https://github.com/jstar0/codexfold/releases) 下载 Linux 版，解压后把 `codexfold` 和 `codexfold-app` 放进一个不会再挪动、又在 `PATH` 里的文件夹，比如 `~/.local/bin`。

3. 关掉 Codex，然后运行：

   ```bash
   codexfold fs service install --apply --canonical-namespace
   codexfold fs namespace activate --apply
   ```

4. 有桌面的话，再装上托盘和窗口：

   ```bash
   sudo apt install libwebkit2gtk-4.1-0
   codexfold-app install
   ```

   在那里看省了多少，开关自动折叠。Debian 和 Fedora 的 GNOME 没有托盘，从应用列表里打开 CodexFold。

现在就能重新打开 Codex。服务随登录启动；只用 SSH 登录的机器，要先运行 `sudo loginctl enable-linger "$USER"`，退出登录后它才会继续运行。

也可以自己编译：

```bash
sudo apt install fuse3 libfuse3-dev gcc    # Fedora：fuse3 fuse3-devel gcc
CGO_ENABLED=1 go install -tags "fuse fuse3" github.com/jstar0/codexfold/cmd/codexfold@main
go install github.com/jstar0/codexfold/cmd/codexfold-app@main
```

## macOS

需要 macOS 27、Xcode 27 和 Go 1.26。Apple 只允许付费开发者给文件系统扩展签名，所以还要在 Xcode 里登录付费的开发者账号。没有账号的话，目前装不了：能直接下载的版本要等签名和公证。

1. 下载并编译。

   ```bash
   git clone https://github.com/jstar0/codexfold && cd codexfold
   ./scripts/build-macos.sh
   ```

2. 运行脚本最后打印的安装命令。如果系统询问，就在“系统设置 > 通用 > 登录项与扩展”里打开 CodexFold。

3. 关掉 Codex，然后运行：

   ```bash
   "$HOME/Library/Application Support/CodexFold/codexfold" fs namespace activate --apply
   ```

菜单栏里能看到省了多少，也能随时关掉自动折叠。

这些文档里的 `codexfold` 命令，在 macOS 上先运行 `cd "$HOME/Library/Application Support/CodexFold"`，再写成 `./codexfold`。

## Windows

Codex 还不能直接读折好的会话，现在只有[命令行](command-line.zh-CN.md)可用。用 v0.5.0-beta.1 或更早的版本挂载过会话文件夹的话，先按[旧版说明](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md)用旧版变回普通文件夹，再装新版。

## 看看装好没有

Linux 和 macOS 上运行：

```bash
codexfold fs service status
```

开头是 `daemon=true`，后面有 `mount=true`，就是在正常工作。Linux 上的 `supervisor=false` 不用管。第一次折叠要等会话闲置满一小时。

## 更新

更新前要完全退出 Codex，否则命令会拒绝执行。已经折好的会话照样能读。换上新版后如果起不来，会自动换回旧版。

- **Linux**：下载新版，解压到另一个文件夹，在那里运行 `codexfold fs service update-binary ./codexfold --apply`。托盘和窗口：先运行 `codexfold-app quit`，换上新的 `codexfold-app`，再运行 `codexfold-app install`。
- **macOS**：在源码文件夹里运行 `git pull && ./scripts/build-macos.sh`，再运行它打印的安装命令。

## 它往系统里加了什么

| | Linux | macOS |
|---|---|---|
| 程序 | 你放的 `codexfold` 和 `codexfold-app` | `~/Applications/CodexFoldFSKit.app`、`~/Library/Application Support/CodexFold` |
| 随登录启动 | `~/.config/systemd/user/com.codexfold.fs.service` | `~/Library/LaunchAgents` 里名字带 `codexfold` 的文件 |
| 托盘和窗口 | `~/.config/autostart` 和 `~/.local/share/applications` 里的 `codexfold.desktop`、`~/.local/share/icons` 里的图标、`~/.local/state/codexfold` | 就在 App 里 |
| 折好的内容 | `~/.codex/fold-store` | 同左 |
| 还没折的文件 | `~/.codex/fold-native` | 同左 |
| 挂载点 | `~/.codex/fold-fs` | 同左 |

CodexFold 以你自己的身份运行，不需要管理员权限。上面的 `sudo` 只用来装系统软件包，或者让服务在你退出登录后继续运行。想撤掉这一切，看[停用和删除](turn-off.zh-CN.md)。
