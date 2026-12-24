# Platform Status

What has been tested on each platform, and what has not. The requirements and
release gates are in the [product contract](superpowers/specs/2026-07-11-transparent-session-filesystem-design.md).
No release may claim production-ready transparent sessions before the gates for
its platform pass.

| Platform | Adapter | Evidence in current source | Readiness |
|---|---|---|---|
| macOS 27 | Apple-native Swift FSKit | Historical signed build 102 real-client and native-mount matrix; current worktree requalification is partial | `fs-engine-preview` |
| Linux | FUSE3 | Every change to `main` installs the release archive on Ubuntu 22.04, 24.04 (arm64) and 26.04, then folds, writes, kills the service and removes it, with the real Codex CLI in use throughout | Preview; machine restarts, power loss, a full disk, updates and other distributions are untested |
| Windows | None | Commands on ordinary files, tested in CI | Commands only |

The transparent filesystem preview has these explicit boundaries:

- macOS now targets an Apple-native Swift FSKit extension connected over a versioned Unix-domain-socket protocol to the Go CodexFold daemon. The signed 2026-07-23 build 102 App/extension and its then-current helper historically passed the isolated mounted-operation, exact-byte, cache-coherency, performance, crash/host-restart, rollback, and real Codex CLI/Desktop matrix. That evidence does not automatically transfer to the current worktree candidate.
- FSKit source metadata is `0.6.0 (123)`. Dated local reports below identify the exact installed helper/UI subsets and their checks; historical build 102 client evidence does not automatically qualify the complete combined source.
- The earlier synchronous FUSE-T NFS route remains historical validation evidence and a development fallback only. FUSE-T's third-party FSKit backend remains rejected after deterministic byte-loss and cache-invalidation failures; it is not the Apple-native FSKit implementation in this repository.
- Linux FUSE3 has real unprivileged read, append, copy-on-write, truncate, archive rename, crash recovery, remount, performance, and `systemd --user` lifecycle evidence. The Codex CLI starts and continues sessions on it; a local stand-in answers for the model. There is no interface yet.
- The first Windows adapter (WinFsp, services and tray) ended with `v0.5.0-beta.1`. It was never mounted in CI, and restarts, power loss and the full Codex desktop flow were untested.
- Production routing remains opt-in. The dated macOS reports below record authorized local helper/UI updates, real mounted checks and continuity observations. The complete combined macOS/Windows source is not installed by this integration, and those subset observations do not establish a new combined-binary Desktop or fault-recovery result.
- CodexFold recovery operates only on CodexFold-owned components. It never quits, restarts, signals, or reopens a running Codex process. On macOS the backend, supervisor, and incident helper are resident; the menu-bar App is restarted after a crash but an explicit user Quit remains a quit.
- The native macOS menu-bar App shows current health, measured space saved, current read/write speed, compact trends, selectable 1-hour/24-hour/7-day/30-day history, and the timeline of failures that lasted at least ten seconds. A standalone menu-bar launch that has never observed or registered the file-service runtime shows an unconnected state instead of reporting a critical incident. History stores only timestamps, health, counts, byte totals, and aggregate transfer rates, never session content.
- This source integration does not install, stop, restart or signal the running CodexFold service, FSKit App/extension or Codex clients. Production installation and lifecycle actions remain separate, explicitly authorized operations.

See [the Linux FUSE3 validation](validation-linux-fuse3.md) and [the macOS canary validation](validation-macos-canary.md) for the evidence boundary. The Linux release archives carry the mount. A plain `go build` is storage-only; platform mounts need the build tags listed in the README and the host prerequisites.
