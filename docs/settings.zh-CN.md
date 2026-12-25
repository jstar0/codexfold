# 设置

[English](settings.md) · [全部文档](README.zh-CN.md)

默认每 5 分钟看一次，闲置满一小时的会话就折，已归档的和没归档的都折。大多数人不用改。

## 改设置

macOS 在 App 的窗口里改。Linux 还没有界面，改 `~/.codex/fold-store/enrollment/policy.json`，没有就新建一个，几秒后生效，不用重启：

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
| `batch_size` | 每轮最多折几段，`0` 是自动 |

六项都要写。写错了会停止折叠，不会猜你的意思。

## 暂停折叠

关掉自动折叠，或者把 `enabled` 改成 `false`。正在折的这一段会停在安全的地方，已经折好的照常读写，不用退出 Codex。

想把折好的也变回普通文件，看[停用和删除](turn-off.zh-CN.md)。

## 折别的文件夹

默认折 `sessions` 和 `archived_sessions`。如果 Codex 以后在 `~/.codex` 里用了别的文件夹，把所有要折的都写进 `~/.codex/.codexfold-roots.json`：

```json
{"roots": [{"name": "sessions"}, {"name": "archived_sessions", "archived": true}]}
```

在运行 `fs namespace activate` 之前写好。已经在用的话，先[停用](turn-off.zh-CN.md)，改完再激活。
