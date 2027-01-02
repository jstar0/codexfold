# 安装和更新

[English](install.md) · [全部文档](README.zh-CN.md)

CodexFold 在本机运行一个小型文件系统，Codex 的会话文件夹由它提供。装好以后，`~/.codex/sessions` 和 `~/.codex/archived_sessions` 会变成指向它的链接，路径不变，Codex 照常用。闲置满一小时的会话会自动折起来。

现在是预览版，先备份 `~/.codex`。

## Linux

在 Ubuntu 22.04、24.04 和 26.04 上测过。需要 systemd 用户会话和 FUSE3。

1. 从 [Releases](https://github.com/jstar0/codexfold/releases) 下载 Linux 版，解压后在那个文件夹里运行：

   ```bash
   ./codexfold-app
   ```

2. 退出 Codex，点“启用 CodexFold”。还缺什么、什么时候可以重新打开 Codex，窗口里都会写。

这样就装好了。两个程序已经放进 `~/.local/bin`，下载的文件夹可以删掉。托盘里能看省了多少，也能开关自动折叠。Debian 和 Fedora 的 GNOME 没有托盘，从应用列表里打开 CodexFold。窗口打不开，是缺 WebKitGTK。运行 `sudo apt install libwebkit2gtk-4.1-0`；Fedora 上是 `sudo dnf install webkit2gtk4.1`，Arch 上是 `sudo pacman -S webkit2gtk-4.1`。

窗口里还可以关掉 Codex 自带的压缩，两种一起用反而更占空间，原因见[设置](settings.zh-CN.md#codex-自带的压缩)。

**没有桌面的机器**，关掉 Codex，在解压出来的文件夹里运行：

```bash
sudo apt install fuse3
./codexfold setup start --apply --codex-compression-off
```

服务随登录启动；只用 SSH 登录的机器，要再运行 `sudo loginctl enable-linger "$USER"`，退出登录后它才会继续运行。

v0.6.0-beta.2 和更早的版本还没有这个窗口，请看[那个版本的说明](https://github.com/jstar0/codexfold/blob/v0.6.0-beta.2/docs/install.zh-CN.md#linux)。

也可以自己编译：

```bash
sudo apt install fuse3 gcc    # Fedora 的包名一样
go install github.com/jstar0/codexfold/cmd/codexfold@main
go install github.com/jstar0/codexfold/cmd/codexfold-app@main
```

## macOS

[下载 Mac 通用版](https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip) · [SHA-256 校验文件](https://github.com/jstar0/codexfold/releases/download/v0.6.0-beta.5/codexfold_0.6.0-beta.5_macos_universal.zip.sha256)

支持 macOS 26 及以上，Apple 芯片和 Intel 芯片的 Mac 用同一个 ZIP。App 已用 Developer ID 签名并通过 Apple 公证。用终端安装即可，无需 Xcode 或开发者账号。发布页上文件名带 `darwin` 的两个压缩包只有命令行工具。

1. 备份 `~/.codex`，完全退出 Codex。下载上面的 ZIP 和校验文件，在终端进入这两个文件所在的目录。运行下面的命令，看到 `OK` 再继续。

   ```bash
   shasum -a 256 -c codexfold_0.6.0-beta.5_macos_universal.zip.sha256
   ```

2. 解压 ZIP。在终端进入包含 `CodexFoldFSKit.app` 的目录，运行下面的命令。它会把 App 装到 `~/Applications` 并启动后台服务。只双击 App 不会安装服务。

   ```bash
   app="$PWD/CodexFoldFSKit.app"
   cli="$app/Contents/Helpers/codexfold"
   "$cli" fs service install --apply --frontend native-fskit --canonical-namespace \
     --binary "$HOME/Library/Application Support/CodexFold/codexfold" \
     --binary-source "$cli" --fskit-app-source "$app"
   ```

3. 如果系统提示，请在「系统设置 → 通用 → 登录项与扩展」里启用 CodexFold。如果上一步因扩展未启用而中断，启用后重做第 2 步。安装成功后，保持 Codex 关闭，运行下面这条命令，让会话目录使用新文件系统。

   ```bash
   "$HOME/Library/Application Support/CodexFold/codexfold" fs namespace activate --apply
   ```

检查服务状态，看到 `daemon=true` 和 `mount=true` 后再打开 Codex。

```bash
"$HOME/Library/Application Support/CodexFold/codexfold" fs service status
```

菜单栏里能看到省了多少空间，也能随时暂停自动折叠。

<details>
<summary>从源码编译</summary>

自己给文件系统扩展签名需要付费的 Apple 开发者账号。安装 Xcode 26 或更新版本和 Go 1.26，在 Xcode 里登录开发者账号。

```bash
git clone https://github.com/jstar0/codexfold && cd codexfold
./scripts/build-macos.sh
```

运行脚本最后打印的安装命令，再按上面的第 3 步操作。

</details>

这些文档里的 `codexfold` 命令，在 macOS 上先运行 `cd "$HOME/Library/Application Support/CodexFold"`，再写成 `./codexfold`。Linux 上提示找不到 `codexfold` 的话，重新登录一次，或者写成 `~/.local/bin/codexfold`。

## Windows

在 Windows 11 的 NTFS 磁盘上测过。

用 v0.5.0-beta.1 或更早的版本挂载过会话文件夹的话，先按[旧版说明](https://github.com/jstar0/codexfold/blob/v0.5.0-beta.1/docs/windows-preview.md)用旧版变回普通文件夹，再装新版。

1. 从 [Releases](https://github.com/jstar0/codexfold/releases) 下载 `codexfold_…_windows_x86_64_setup.exe` 并打开。安装程序还没有签名，Windows 可能提示**Windows 已保护你的电脑**：点**更多信息**，再点**仍要运行**。同一页的 `checksums.txt` 里有它的 SHA-256。如果智能应用控制或杀毒软件直接拦下，不给选择，那暂时还装不了。

2. 点**安装**。Windows 会请你授权一次。程序复制好以后会打开 CodexFold 的窗口，这时还没有动过你的会话。

3. 关掉 Codex，在窗口里点**启用 CodexFold**。什么时候能重新打开 Codex，窗口会告诉你。

这样就装好了。托盘图标会显示省了多少空间，也能开关自动折叠。服务随登录启动。

这些文档里的 `codexfold` 命令，先在 PowerShell 里运行 `cd "$env:LOCALAPPDATA\Programs\CodexFold"`，再写成 `.\codexfold`。

授权是为了 WinFsp（挂载用的驱动，安装程序自带）和它的一项设置 `MountUseMountmgrFromFSD`。这项设置让 WinFsp 可以替非管理员用户向 Windows 登记挂载。没有登记，Windows 就没法告诉 Codex 会话文件的真实路径，Codex 会拒绝继续这段会话。它对电脑上所有用 WinFsp 的程序都有效，WinFsp 默认是关着的，卸载 CodexFold 时会改回原样，它装上的 WinFsp 也会一起卸掉；电脑上还有别人在用 CodexFold 的话，两样都留着。你本来就有 WinFsp 的话，不会动它；设置也本来就开着的话，Windows 不会弹窗。CodexFold 平时运行不需要管理员权限。

窗口里还可以关掉 Codex 自带的压缩，它会妨碍折叠，原因见[设置](settings.zh-CN.md#codex-自带的压缩)。

**不用安装程序的话**，先装 [WinFsp](https://winfsp.dev/rel/) 2.1 或更新的版本，把 Windows 压缩包里的 `codexfold.exe` 和 `codexfold-service.exe` 一起放进一个固定的、已加入 `PATH` 的文件夹，关掉 Codex，然后运行下面这条命令。这样装没有托盘图标。

```powershell
codexfold setup start --apply --codex-compression-off
```

也可以自己编译：

```powershell
go install github.com/jstar0/codexfold/cmd/codexfold@main
go install -ldflags=-H=windowsgui github.com/jstar0/codexfold/cmd/codexfold-service@main
```

CodexFold 使用了 [WinFsp - Windows File System Proxy](https://github.com/winfsp/winfsp)，Copyright (C) Bill Zissimopoulos。

## 看看装好没有

运行：

```bash
codexfold fs service status
```

开头是 `daemon=true`，后面有 `mount=true`，就是在正常工作。Linux 上的 `supervisor=false` 不用管。第一次折叠要等会话闲置满一小时。

## 更新

更新前要完全退出 Codex，否则命令会拒绝执行。已经折叠的会话不用转换格式。换上新版后如果起不来，会自动换回旧版。如果有会话读出来全是零或已经打不开，先保留所有文件，看看[更新后能恢复哪些内容](releases/v0.6.0-beta.4.md)。

- **Linux**：下载新版，解压到另一个文件夹，在那里运行 `codexfold fs service update-binary ./codexfold --apply`。托盘和窗口：先运行 `codexfold-app quit`，用新的替换 `~/.local/bin/codexfold-app`，再运行 `codexfold-app install`。
- **macOS**：先从菜单栏的「…」选择「退出 CodexFold 菜单栏」。使用下载版时，按 [macOS 安装步骤](#macos)校验并安装新包。已自行编译的用户可在源码目录运行 `git pull && ./scripts/build-macos.sh`，再运行脚本打印的安装命令。安装程序只允许用更高的构建号替换内容不同的 App。如果已经装了自行编译的 127 版，请保留原版，等下一版再切换。
- **Windows**：打开新的安装程序，点**更新**。不用安装程序的话，把新版解压到另一个文件夹，在那里运行 `.\codexfold.exe fs service update-binary .\codexfold.exe --apply`。它会把 `codexfold-service.exe` 一起换掉，所以两个程序要放在一起。

## 它往系统里加了什么

| | Linux | macOS | Windows |
|---|---|---|---|
| 程序 | `~/.local/bin` 里的 `codexfold` 和 `codexfold-app`；原来的文件夹已经在 `PATH` 里的话，就留在原处 | `~/Applications/CodexFoldFSKit.app`、`~/Library/Application Support/CodexFold` | `%LOCALAPPDATA%\Programs\CodexFold`，以及**设置 > 应用**里的一项；不用安装程序的话，在你放的地方 |
| 随登录启动 | `~/.config/systemd/user/com.codexfold.fs.service` | `~/Library/LaunchAgents` 里名字带 `codexfold` 的文件 | 任务计划程序里的 `com.codexfold.fs-` 加你的用户 ID，以及 `%USERPROFILE%\.codexfold` |
| 托盘和窗口 | `~/.config/autostart` 和 `~/.local/share/applications` 里的 `codexfold.desktop`、`~/.local/share/icons` 里的图标、`~/.local/state/codexfold` | 就在 App 里 | `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 里的 `CodexFold`、开始菜单里的 `CodexFold`，以及 `%LOCALAPPDATA%\CodexFold` |
| Codex 的设置 | 如果你让 CodexFold 关掉 Codex 自带的压缩，`~/.codex/config.toml` 里会多一行 | 同左 | 同左 |
| 折好的内容 | `~/.codex/fold-store` | 同左 | 同左 |
| 还没折的文件 | `~/.codex/fold-native` | 同左 | 同左 |
| 挂载点 | `~/.codex/fold-fs` | 同左 | 同左 |
| 驱动和系统设置 | 没有 | 系统有一份名单，从中挑选启动哪个扩展；CodexFold 会把自己的其他副本从名单里去掉，副本本身不动 | WinFsp（原来没有才装）、它的设置 `MountUseMountmgrFromFSD`（原来关着才改），以及记着原来情况的 `HKLM\SOFTWARE\CodexFold` |

CodexFold 以你自己的身份运行，不需要管理员权限；Windows 上只有 WinFsp 和它的设置需要。上面的 `sudo` 只用来装系统软件包，或者让服务在你退出登录后继续运行。想撤掉这一切，看[停用和删除](turn-off.zh-CN.md)。
