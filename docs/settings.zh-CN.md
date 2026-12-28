# 设置

[English](settings.md) · [全部文档](README.zh-CN.md)

默认每 5 分钟看一次，闲置满一小时的会话就折，已归档的和没归档的都折。一轮折不完，歇一会儿就接着折。大多数人不用改。

## 改设置

在 App 的窗口里改。没有桌面的机器，改 `~/.codex/fold-store/enrollment/policy.json`，没有就新建一个，几秒后生效，不用重启：

```json
{
  "version": 1,
  "enabled": true,
  "interval": "5m",
  "stable_for": "1h",
  "archived_only": false,
  "batch_size": 0
}
```

| | |
|---|---|
| `enabled` | 改成 `false` 就暂停折叠 |
| `interval` | 多久检查一次 |
| `stable_for` | 闲置多久才折 |
| `archived_only` | 改成 `true` 就只折已归档的 |
| `batch_size` | 每轮最多折几段，`0` 是自动。自己填了数字，每一轮都会等满 `interval` |

六项都要写。写错了会停止折叠，不会猜你的意思。

## 暂停折叠

关掉自动折叠，或者把 `enabled` 改成 `false`。做完当前这一步就停，已经折好的照常读写，不用退出 Codex。

想把折好的也变回普通文件，看[停用和删除](turn-off.zh-CN.md)。

## Codex 自带的压缩

会话一周没用，Codex 可能会自己把它压缩起来。和 CodexFold 一起用反而更占空间：压缩过的文件里，找不出几段会话之间重复的内容；想接着聊，Codex 还得先把整个文件解开。建议关掉它。

在 Linux 和 Windows 上，第一次设置时窗口里就能关，之后窗口里也有开关。macOS 或者没有桌面的机器，运行：

```bash
codexfold codex-compression off
```

重新打开 Codex 后生效。CodexFold 只在 `~/.codex/config.toml` 的 `[features]` 下写一行 `local_thread_store_compression = false`，别的内容不动。运行 `codexfold codex-compression on`，或者[停用 CodexFold](turn-off.zh-CN.md)，都会恢复成原来的样子。

- 只运行 `codex features disable local_thread_store_compression` 不够：它不会往这个文件里写东西，要不要压缩还是 Codex 说了算。
- Codex 已经压缩过的会话会保持原样，等你接着聊时才解开。

## 折别的文件夹

默认折 `sessions` 和 `archived_sessions`。如果 Codex 以后在 `~/.codex` 里用了别的文件夹，把所有要折的都写进 `~/.codex/.codexfold-roots.json`：

```json
{"roots": [{"name": "sessions"}, {"name": "archived_sessions", "archived": true}]}
```

在运行 `fs namespace activate` 之前写好。已经在用的话，先[停用](turn-off.zh-CN.md)，改完再激活。
