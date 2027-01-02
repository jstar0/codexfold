# 停用和删除

[English](turn-off.md) · [全部文档](README.zh-CN.md)

Windows 上在**设置 > 应用**里卸载 CodexFold 就行，它会写回每个文件并删掉其余的一切，可以直接看[最后](#windows)。其他系统用三条命令把每个文件完整写回，会话文件夹变回普通文件夹，里面的文件一个不少。只想暂停折叠，看[设置](settings.zh-CN.md#暂停折叠)。

## 停用

先关掉 Codex。在 Mac 上，点菜单栏里的 CodexFold 图标，选择「… → 退出 CodexFold 菜单栏」。这样停服务时，系统就不会把菜单栏程序重新拉起。然后运行 `cd "$HOME/Library/Application Support/CodexFold"`，再把下面每条开头的 `codexfold` 换成 `./codexfold`。

**第一步，写回所有文件。** 可用空间要不少于所有会话原来的大小，因为折好的那一份要到后面“删除”那一步才删。原来多大，App 里有；没有桌面就运行 `du -shcL --apparent-size ~/.codex/sessions ~/.codex/archived_sessions`。会话多的话要等一会儿。

```bash
codexfold fs restore-all --apply
```

看到 `failed=0` 和 `ready_to_deactivate=true` 再继续。如果有文件没写回，请保留 `fold-store`、`fold-native` 和会话文件夹。先查看该文件的报错，解决以后再运行一次。这时想反悔，运行 `codexfold fs restore-all --cancel` 就会恢复折叠。

CodexFold 的文件系统挂载不了时也能这样写回，比如没有权限打开 `/dev/fuse`，或者 WinFsp 已经卸载。在 macOS 上，挂载还在但没有响应时也可以。这时它会先等服务放开文件，最多 30 秒。在 Linux 和 Windows 上，如果服务本身卡死了，到时间后它会被结束，正在等文件的程序会收到错误。

旧版生成的存储包里可能缺少文件的一部分。如果保留的原件与折叠时记录的长度和 SHA-256 一致，CodexFold 可以用它写回文件，再接上后来追加的内容。无法核实原件时，CodexFold 会停止写回这个文件。

**第二步，停止服务，换回普通文件夹。**

```bash
codexfold fs service stop --apply
```

```bash
codexfold fs namespace deactivate --apply
```

如果 CodexFold 关过 Codex 自带的压缩，最后这条命令也会把那项设置恢复原样。现在可以打开 Codex 了。

## 删除

停用之后，`~/.codex/sessions` 里已经是完整的普通文件，下面这些可以删。

**先看 `restore-all` 输出里的 `only_in_store`。** 如果不是 0，说明有些手动折叠的会话（比如用过 `fold --remove-source`）没有普通文件，删掉 `fold-store` 它们就没了。输出下面列出了是哪几段，想留的逐个运行 `codexfold materialize <会话 ID>` 放回原处。

**Linux**

```bash
codexfold-app remove
systemctl --user disable com.codexfold.fs.service
rm ~/.config/systemd/user/com.codexfold.fs.service
rm -r ~/.codex/fold-store ~/.codex/fold-native
```

没装过托盘的话，跳过第一行。最后删掉 `codexfold` 和 `codexfold-app` 两个程序本身，它们在 `~/.local/bin`，或者你自己放的地方。

**macOS**

确认已退出 CodexFold 菜单栏并完成上面的停用步骤，再删除以下文件。

- `~/Library/LaunchAgents` 里名字带 `codexfold` 的文件
- `/Applications` 或 `~/Applications` 里的 `CodexFoldFSKit.app`
- `~/Library/Application Support/CodexFold`
- `~/Library/Group Containers/group.vip.jstar.codexfold`
- `~/.codex/fold-store` 和 `~/.codex/fold-native`

### Windows

**用安装程序装的**：关掉 Codex，在**设置 > 应用**里找到 CodexFold，点**卸载**。它会先把每个会话完整写回，需要的空闲空间和这些会话的原始大小一样多。只要有一个写不回来，就什么都不删。手动折叠的会话已经没有普通文件，或者它的记录坏了时，它会先列出是哪几段。你可以取消，先把它们放回，也可以选择永久删除它们，继续卸载。然后删掉 CodexFold 加的所有东西，WinFsp 的设置和 Codex 自带的压缩都改回原样。WinFsp 本身只有在是安装程序装的、又没有别的程序在用时才会卸载。电脑上还有别人在用 CodexFold 的话，WinFsp 和它的设置都会留着。要改 WinFsp 或它的设置时，Windows 会请你授权。

**不是用安装程序装的**，先按上面的步骤停用，再在 PowerShell 里运行：

```powershell
schtasks /Delete /F /TN "com.codexfold.fs-$([Security.Principal.WindowsIdentity]::GetCurrent().User)"
Remove-Item -Recurse "$HOME\.codexfold", "$HOME\.codex\fold-store", "$HOME\.codex\fold-native"
```

再删掉 `codexfold.exe` 和 `codexfold-service.exe`。要是漏了第一行，只要那两个程序还在，任务和 `.codexfold` 也会在你下次登录时自动删除。

如果 WinFsp 的设置 `MountUseMountmgrFromFSD` 是 CodexFold 打开的，`fs namespace deactivate` 会把它改回原样，这时 Windows 会请你授权。这台电脑上还有别人在用 CodexFold 时，它会保持打开。你要是拒绝，命令会告诉你以后该运行什么。如果没有别的程序需要 WinFsp，在**设置 > 应用**里卸载它。

每个系统都请留着 `~/.codex/fold-fs`。里面只有两个链接，不占空间；Codex 在 CodexFold 运行期间记下的路径，靠它们还能打开。旁边的小文件 `~/.codex/.codexfold-retired-mount` 也请留着，以后重新安装时，靠它认出这两个链接是 CodexFold 建的。
