# Settings

[简体中文](settings.zh-CN.md) · [All documentation](README.md)

By default CodexFold looks every 5 minutes and folds sessions that have been idle for an hour, archived or not. Most people never change this.

## Change the settings

On macOS, change them in the App's window. Linux has no interface yet: edit `~/.codex/fold-store/enrollment/policy.json`, or create it if it is not there. It takes effect within seconds, without a restart:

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
| `enabled` | `false` pauses folding |
| `interval` | How often it looks for idle sessions |
| `stable_for` | How long a session must be idle |
| `archived_only` | `true` folds only archived sessions |
| `batch_size` | The most sessions folded in one round; `0` is automatic |

Include all six. If the file cannot be understood, folding stops instead of guessing.

## Pause folding

Turn off automatic folding, or set `enabled` to `false`. CodexFold finishes the current step and stops. Folded sessions stay readable and writable, and Codex can stay open.

To turn folded sessions back into ordinary files as well, see [Turn off and remove](turn-off.md).

## Fold other folders

CodexFold folds `sessions` and `archived_sessions`. If Codex starts using other folders in `~/.codex`, list every folder you want folded in `~/.codex/.codexfold-roots.json`:

```json
{"roots": [{"name": "sessions"}, {"name": "archived_sessions", "archived": true}]}
```

Write it before you run `fs namespace activate`. If CodexFold is already on, [turn it off](turn-off.md), change the list, and activate it again.
