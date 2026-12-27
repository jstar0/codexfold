# 命令行

[English](command-line.md) · [全部文档](README.zh-CN.md)

这些命令分析、折叠和还原普通文件，不用安装文件系统服务，Linux、macOS 和 Windows 都能用。

这样折叠默认保留原文件，所以不省空间；删掉原文件能省，但还原之前 Codex 打不开这段会话。想让折好的会话随时能用，请在 Linux 或 macOS 上[安装](install.zh-CN.md)。

会改动文件的命令默认只预览，加上 `--apply` 才真的执行。

从 [Releases](https://github.com/jstar0/codexfold/releases) 下载，或者用 Go 安装：

```bash
go install github.com/jstar0/codexfold/cmd/codexfold@main
```

## 看看有多少重复

```bash
codexfold scan --all
codexfold scan --all --limit 20      # 只看最大的 20 段
```

它只读不改，会话多的话要跑几分钟。加上 `--index ~/codexfold-scan.sqlite --incremental`，下次只看变过的文件。

## 折叠和还原一段会话

```bash
codexfold fold <会话 ID>             # 预览能省多少
codexfold fold <会话 ID> --apply     # 折好存进 ~/.codex/fold-store
codexfold unfold <会话 ID> --to 还原后的文件.jsonl
```

折叠不会动原文件。想连原文件一起删，要再加 `--remove-source`；没归档的会话还要加 `--allow-active`。删之前会完整还原一遍，对上了才删。删掉后 Codex 就读不到这段会话了，需要时用 `codexfold materialize <会话 ID>` 放回原处。这时唯一的一份在 `fold-store` 里，删它之前要先放回。

## 比较和归档

```bash
codexfold contains <A> <B>                # A 的内容是不是完整地包含在 B 里
codexfold fork-family show <会话 ID>       # 这段会话分叉出了哪些
codexfold fork-family compare <A> <B>     # 两段会话有多少相同
codexfold archive <会话 ID> --apply        # 归档一段会话
codexfold remove-contained <A> <B> --apply # A 完整包含在 B 里时，删掉已归档的 A
```

`remove-contained` 要求 A 已经归档，并且归档之后用 `fold <A> --apply --overwrite` 折过一次。折好的那一份会留着，随时能还原。`archive` 和 `remove-contained` 中途断了，用同名的 `recover` 子命令接着做完或退回去。

## 检查和清理

```bash
codexfold doctor          # 把每个折好的文件都还原比对一遍
codexfold gc --apply      # 删掉没有文件再用到的内容
```

所有选项都能用 `codexfold <命令> --help` 查到。
