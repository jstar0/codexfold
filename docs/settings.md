# Settings

[简体中文](settings.zh-CN.md) · [All documentation](README.md)

By default CodexFold looks every 5 minutes and folds sessions that have been idle for an hour, archived or not. If more are ready than fit into one round, the next round follows after a short pause. Most people never change this.

## Change the settings

Change them in the App's window. On a machine without a desktop, edit `~/.codex/fold-store/enrollment/policy.json`, or create it if it is not there. It takes effect within seconds, without a restart:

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
| `batch_size` | The most sessions folded in one round; `0` is automatic. With a number of your own, every round waits for `interval` |

Include all six. If the file cannot be understood, folding stops instead of guessing.

## Pause folding

Turn off automatic folding, or set `enabled` to `false`. CodexFold finishes the current step and stops. Folded sessions stay readable and writable, and Codex can stay open.

To turn folded sessions back into ordinary files as well, see [Turn off and remove](turn-off.md).

## Codex's own compression

Codex can compress a session itself after a week without use. Together with CodexFold that takes up more space: what several sessions have in common can no longer be found in a compressed file, and Codex has to unpack the whole file before you can continue. We recommend turning it off.

On Linux and Windows, the setup window offers this, and the window has the switch. On macOS or without a desktop, run:

```bash
codexfold codex-compression off
```

It takes effect when you open Codex again. CodexFold writes one line, `local_thread_store_compression = false`, under `[features]` in `~/.codex/config.toml` and leaves the rest of the file alone. `codexfold codex-compression on` puts back what was there before, and so does [turning CodexFold off](turn-off.md).

- `codex features disable local_thread_store_compression` is not enough. It writes nothing into that file, and then Codex decides.
- Sessions that Codex has already compressed stay that way until you continue them.

## Fold other folders

CodexFold folds `sessions` and `archived_sessions`. If Codex starts using other folders in `~/.codex`, list every folder you want folded in `~/.codex/.codexfold-roots.json`:

```json
{"roots": [{"name": "sessions"}, {"name": "archived_sessions", "archived": true}]}
```

Write it before you run `fs namespace activate`. If CodexFold is already on, [turn it off](turn-off.md), change the list, and activate it again.
