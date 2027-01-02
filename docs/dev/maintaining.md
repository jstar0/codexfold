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
- **Never write into the list of allowed extensions** (`enabledModules.plist` of `group.com.apple.fskit.settings`). `fskit_agent` keeps it in memory, does not read it again and writes its own over it. Only the switch in System Settings works, or ending `fskitd` and `fskit_agent` as an administrator, which our tests do on throw-away machines. macOS tells only an App with the signature of a developer team whether its extension is allowed.
- **Look at the module's path after a restart**, with `pluginkit -mAvvv -p com.apple.fskit.fsmodule`. Every copy of the App that macOS has ever seen is a candidate, also one in a backup folder.
- **A slow answer is not an outage.** On a busy Mac, the check for the mount runs out of time while everything works. The supervisor then asks the daemon, and reports a problem only when the daemon does not answer either.

## Running the release tests

Open **Actions → Release tests → Run workflow**. Enter a published version
such as `v0.6.0-beta.3` or the ID after `/actions/runs/` in the URL of a
successful **CI** run in this repository. The Windows setup and Linux
archives must still be available. The workflow verifies their digests.
For a published release, it checks the downloads against `checksums.txt`.

The **report** job puts one row per system in the run summary. A missing
result fails the report. Open the corresponding job to see the first error.
Check **Retained / deferred** even on a successful run. These are counts of
log lines about retained sessions and deferred reloads across all restarts.

- Windows and Linux start with the last release published before the
  selected CI run or version, including prereleases. The workflow checks
  its downloads against that release's checksums. Each system folds files,
  changes some of them, updates to the selected build and compares all the
  files after updating and after removal. The table names the earlier
  version. The first Windows setup, `v0.6.0-beta.3`, has no predecessor
  to update from. Its Windows row says so.
- Windows and Ubuntu 26.04 also run four writers against 200 generated
  files for ten minutes. The test kills and restarts its own service.
  A Windows deletion that returns during a kill and leaves all the old
  bytes is counted separately. A successful truncate must give exactly
  the requested bytes.
- macOS 26 and 27 run the same writers and kills. This workflow builds
  the App and the command from the selected revision and mounts them
  without a distribution signature. On two more machines the first window
  of the App sets CodexFold up, before it is updated and removed. Test the
  signed ZIP separately on a clean Mac: put the App into `/Applications`,
  and run `scripts/test-macos-setup.py` there.
- macOS 26 and 27 run them a second time without the extension, the last
  resort when macOS does not start it. There the extension is also taken
  away and given back, and then every new one is frozen. Versions up to `v0.6.0-beta.5` fail these two rows,
  because they cannot do that.
- On Linux and macOS there is also a session compressed the way Codex does
  it, next to an ordinary file with the same content. The test waits until
  its content is only in the store. It must read back the same through more
  folding, a restart, restore and removal.
- After writes stop, the test samples the numbers of folded files,
  retained originals and loose objects every ten seconds for five to
  fifteen minutes. Check the CPU reading for each minute too. A service
  can stay busy even when the counts stop changing.
- The test compares the files, stops the service, rebuilds the pack and
  runs both doctors. If the pack is refused only because the service was
  stopped while it recorded a session, the service runs once more until
  it is quiet. A second refusal, or any other reason, fails the test. It
  checks the bytes and directory listings again after restart, restore
  and deactivation.

Use disposable GitHub runners only. A passing run does not cover a power
cut or everyday use on a personal computer. Keep the job link and any
warnings from the service with the release evidence.

## Release

1. Put the new version in `VERSION`, `CHANGELOG.md`, `docs/releases/v<version>.md` and the App's version and build number, in one pull request.
2. Run `scripts/check-release.sh` and `scripts/test-cross-platform.sh`, and a complete run on a real machine for every platform that has a mount. Before tagging, run **Release tests** with the CI run ID of the release commit and review the summary.
3. Say in the release notes what is new, what was tested and what was not.
4. Merge, then tag that commit on `main` as `v<version>`. The workflow builds the archives, `checksums.txt` and the release from the notes.
5. Check an archive against `checksums.txt`, start the program inside it, and look at the release page before making it public.

Never attach an Apple Development build. A public Mac app needs a Developer ID signature, notarization and a test on a clean Mac. For a ZIP added after the release workflow ran, upload its own `.zip.sha256` file and link both files in the release notes. Verify the public download and its stapled ticket.

When an update goes wrong on a real machine, keep the evidence, go back to the last version that worked, compare whole files, and leave folding off until the cause is known.

## What stays out of the repository

Real sessions, their ids, titles and paths, databases, credentials, provisioning profiles, built Apps and logs. Test files are generated. Use `.bin` for test files that are not valid JSONL.
