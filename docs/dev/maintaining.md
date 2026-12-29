# Maintaining CodexFold

What a maintainer needs beyond [CONTRIBUTING.md](../../CONTRIBUTING.md): what a test proves, how to test the macOS mount without touching real sessions, and how to release. How the code works is in [architecture.md](architecture.md).

## What a test proves

| Test | Proves | Does not prove |
|---|---|---|
| Unit tests and fixtures | The code path they run | That a mount works |
| `scripts/test-install.sh` | A release archive installs, folds, writes, recovers from `SIGKILL` and uninstalls, with the real Codex CLI | Power loss, a full disk, the desktop app |
| Mounted tests on macOS | The FSKit extension built from this source. CI runs them on macOS 26 and 27 | An older or a newer build, and the signature that everybody else needs |
| A run on the maintainer's Mac | That build on that Mac | A first installation somewhere else |

[Platform status](../platform-status.md) says what has been done, with the date and the version. Update it together with the evidence, and take back what no longer holds.

## Before merging

CI checks formatting, runs `go vet`, the tests on Linux, macOS and Windows, the race detector and the install test on three Ubuntu versions and on Windows, the mounted tests on macOS 26 and 27, the tray program with its real window on Ubuntu and Windows, and builds every release target. For changes under `platform/darwin/fskit`, also:

- change `project.yml`, run XcodeGen and commit both;
- run `scripts/test-native-fskit-cache.sh`;
- negotiate a changed wire format, so that an older peer still works. A file descriptor is sent only for a read-only handle, and every descriptor received is closed on every path.

## Testing the macOS mount

Never point a test at `~/.codex`. Use a throwaway Codex home, store, mount point and service label:

```bash
CODEXFOLD_NATIVE_FSKIT_MOUNT=/absolute/throwaway/mount \
CODEXFOLD_NATIVE_FSKIT_NATIVE_ROOT=/absolute/throwaway/native \
go test ./internal/mountfs -run '^TestNativeFSKitMounted' -count=1 -v
```

`scripts/run-isolated-codex-acceptance.sh` and `scripts/run-real-fold-acceptance.sh` run a separate Codex against a throwaway home and check afterwards that the real one did not change. `--help` explains them. Close Codex before testing an App update under the installed App's identity.

macOS keeps some state of its own that is easy to break:

- **Never run `pluginkit -r` on an installed module.** The extension can then stay unavailable until the next login. Replace the App's `Contents` in place and register it again, which `fs service install` does.
- **Stop the service before replacing the App by hand.** Otherwise `fskitd` keeps the old mount point, and every mount fails with `exit status 69` and `NSCocoaErrorDomain 516` in the log. `sudo killall -9 fskitd` clears it.
- **Look at the module's path after a restart**, with `pluginkit -mAvvv -p com.apple.fskit.fsmodule`. Every copy of the App that macOS has ever seen is a candidate, also one in a backup folder.
- **A slow answer is not an outage.** On a busy Mac, the check for the mount runs out of time while everything works. The supervisor then asks the daemon, and reports a problem only when the daemon does not answer either.

## Release

1. Put the new version in `VERSION`, `CHANGELOG.md`, `docs/releases/v<version>.md` and the App's version and build number, in one pull request.
2. Run `scripts/check-release.sh` and `scripts/test-cross-platform.sh`, and a complete run on a real machine for every platform that has a mount.
3. Say in the release notes what is new, what was tested and what was not.
4. Merge, then tag that commit on `main` as `v<version>`. The workflow builds the archives, `checksums.txt` and the release from the notes.
5. Check an archive against `checksums.txt`, start the program inside it, and look at the release page before making it public.

Never attach a locally signed App. A download needs a Developer ID signature, notarization and a test on a clean Mac.

When an update goes wrong on a real machine, keep the evidence, go back to the last version that worked, compare whole files, and leave folding off until the cause is known.

## What stays out of the repository

Real sessions, their ids, titles and paths, databases, credentials, provisioning profiles, built Apps and logs. Test files are generated. Use `.bin` for test files that are not valid JSONL.
