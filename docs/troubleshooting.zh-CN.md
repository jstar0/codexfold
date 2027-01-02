# 遇到问题

[English](troubleshooting.md) · [全部文档](README.zh-CN.md)

先看服务在不在运行，CodexFold 的窗口里也有。Windows 先运行 `cd "$env:LOCALAPPDATA\Programs\CodexFold"`，再把 `codexfold` 写成 `.\codexfold`；macOS 先运行 `cd "$HOME/Library/Application Support/CodexFold"`，再把 `codexfold` 写成 `./codexfold`。

```bash
codexfold fs service status
```

开头是 `daemon=true`，后面有 `mount=true`，就是正常的。

## 会话打不开，或者会话文件夹是空的

先别新建会话文件夹，也别往 `~/.codex/fold-fs` 里放文件，否则新旧会话会分成两处。服务停了，会话文件夹看起来就是空的。启动它，再打开看看：

```bash
codexfold fs service start --apply
```

还是空的话：

- **macOS**：CodexFold 会一直自己修，有程序卡死时最多要十分钟左右。还不行的话，退出 Codex，让它放开文件夹，或者重启 Mac。
- **Linux 和 Windows**：CodexFold 卡死时会自己恢复，大约要五分钟。有程序正打开着会话时，最多十二分钟左右。那个程序会报错，要重新打开会话。如果是挂载不上，比如没装 `fuse3` 或 WinFsp，或者 `~/.codex/fold-fs` 里有文件，它会一直重试，原因消除后自己恢复。缺 `fuse3` 或 WinFsp 时，十秒后窗口里就会写明。其他原因写在日志 `~/.codex/fold-store/service/logs/stderr.log` 里。
- **Ubuntu 26.04**，日志里有 `fusermount3: mount failed: Permission denied`：这个系统只允许用户在自己的主目录、`/mnt`、`/media`、`/tmp` 和 `/run/user` 里挂载。如果 `CODEX_HOME` 指向别处，把那个文件夹移到这些位置，最好是主目录。

## macOS 启动不了 CodexFold 的扩展

CodexFold 先用大约一分钟把能修的都试一遍，扩展完全没有响应时要几分钟，还不行就绕开扩展，改用 macOS 自带的 NFS 客户端挂载会话。你可以照常用，数据也不会离开这台 Mac。这只是应急：每次写入都要等磁盘写完，大约 4 毫秒，期间 Codex 也没法压缩旧会话。从什么时候开始、因为什么，`codexfold fs service status` 里都有。

CodexFold 一分钟后会再试扩展，之后越试越少，最后每半小时一次。扩展能用了，等没有程序在用会话时，它就自动换回去。一直没换回去的话：

1. 系统更新后，扩展可能被关掉。在“系统设置 > 通用 > 登录项与扩展”里重新打开 CodexFold。
2. 重启 Mac。

## 一直没在折

按顺序看：

1. 自动折叠是不是关着。App 里有开关，没有桌面就看[设置](settings.zh-CN.md)。
2. 会话有没有闲置满一小时。Codex 里还开着的会话，要等它不再写入。
3. 磁盘空余有没有 5 GB。不够就不会开始折，有空间后自己继续。
4. Linux 上看日志 `~/.codex/fold-store/service/logs/stderr.log` 里写了什么。
   - `native writer probe requires lsof`：v0.6.0-beta.1 和更早的版本需要这个程序。更新，或者运行 `sudo apt install lsof`，不用重启服务。
   - `this disk does not support file leases`：在这块盘上看不出哪些文件正在写，所以一直不折。有些网络盘会这样，`~/.codex` 要放在本地磁盘上。

它在做什么，App 里会写。没有桌面就看 `~/.codex/fold-store/enrollment/status.json` 里的 `phase`：`idle` 是在等下一次检查，`disabled` 是关着。

## 折了，磁盘空间却没多出多少

- 旧副本要等验证完才删，而且正在用的文件不会动。过一会儿，或者关掉 Codex 再看。
- macOS 的时间机器会在本机留快照，删掉的内容最多 24 小时后才真正腾出来。
- 能省多少，看会话里有多少重复。只有几段会话的话，省不了太多。

## Codex 的存储页面里看不到会话了

Codex 的这个页面不统计链接的文件夹，所以 CodexFold 运行时，会话会从那里消失。会话本身没有少，要看占了多少，以 CodexFold 的 App 为准。

## 更新时命令拒绝执行

Codex 还没完全退出。桌面 App、命令行和后台的 `codex` 都要关掉。

## 检查所有内容是否完好

```bash
codexfold fs doctor
```

它会把每个折好的文件都还原比对一遍，只读不改。几千段会话要跑几分钟。

## 还是不行

到 [Issues](https://github.com/jstar0/codexfold/issues) 说一声，写上系统版本、`codexfold --version` 和 `fs service status` 的输出。App 里可以导出诊断，里面没有聊天内容。别把会话文件贴上来。
