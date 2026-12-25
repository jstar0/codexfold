# 停用和删除

[English](turn-off.md) · [全部文档](README.zh-CN.md)

三条命令把每个文件完整写回，会话文件夹变回普通文件夹，里面的文件一个不少。只想暂停折叠，看[设置](settings.zh-CN.md#暂停折叠)。

## 停用

先关掉 Codex，并确认磁盘放得下还原后的全部内容。要多大，macOS 的 App 里写着原本占多少；Linux 上运行 `du -shcL --apparent-size ~/.codex/sessions ~/.codex/archived_sessions`。

```bash
codexfold fs restore-all --apply
codexfold fs service stop --apply
codexfold fs namespace deactivate --apply
```

macOS 先运行 `cd "$HOME/Library/Application Support/CodexFold"`，再把每条开头的 `codexfold` 换成 `./codexfold`。

第一条要把所有文件写回，会话多的话要等一会儿。如果它报告有文件没写回，先别往下走：原来的内容都还在，处理完再运行一次。中途改主意，用 `codexfold fs restore-all --cancel` 恢复折叠。

做完就可以打开 Codex 了。

## 删除

停用之后，`~/.codex/sessions` 里已经是完整的普通文件，下面这些可以删。

**Linux**

```bash
systemctl --user disable com.codexfold.fs.service
rm ~/.config/systemd/user/com.codexfold.fs.service
rm -r ~/.codex/fold-store ~/.codex/fold-native
```

最后删掉 `codexfold` 程序本身。

**macOS**

先在菜单栏里退出 CodexFold，然后删掉：

- `~/Library/LaunchAgents` 里名字带 `codexfold` 的文件
- `~/Applications/CodexFoldFSKit.app`
- `~/Library/Application Support/CodexFold`
- `~/.codex/fold-store` 和 `~/.codex/fold-native`

两个系统都请留着 `~/.codex/fold-fs`。里面只有两个链接，不占空间；Codex 在 CodexFold 运行期间记下的路径，靠它们还能打开。
