#!/usr/bin/env bash
# Builds the App, mounts it and runs the tests that need a real mount. Only for
# GitHub's machines, see install-unsigned-macos-app.sh.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo "this test changes the Mac it runs on; it is meant for GitHub's machines" >&2; exit 1; }
work=$HOME/codexfold-mount-test
resource="$HOME/Library/Group Containers/group.vip.jstar.codexfold/mount-test"
mkdir -p "$work/home/sessions" "$work/native" "$work/mount" "$resource"

(cd "$root" && go build -o "$work/codexfold" ./cmd/codexfold && go test -c -o "$work/mountfs.test" ./internal/mountfs) &
"$root/scripts/install-unsigned-macos-app.sh"
wait %1

"$work/codexfold" fs serve --apply --canonical-namespace --frontend native-fskit --codex-home "$work/home" --store "$work/store" \
  --mount "$work/mount" --native-root "$work/native" --fskit-resource "$resource" > "$work/serve.log" 2>&1 &
service=$!
for _ in $(seq 60); do [[ -S "$resource/daemon.sock" ]] && break; sleep 0.5; done
started=$(date "+%Y-%m-%d %H:%M:%S")
if ! perl -e 'alarm 90; exec @ARGV' mount -F -o nobrowse -t codexfoldnative "$resource" "$work/mount"; then
  cat "$work/serve.log"
  /usr/bin/log show --start "$started" --style compact --predicate 'process IN {"fskitd", "fskit_agent", "amfid"} OR process CONTAINS "CodexFold"' | tail -40
  exit 1
fi
mount | grep "$work/mount"

status=0
(cd "$root/internal/mountfs" && CODEXFOLD_NATIVE_FSKIT_MOUNT="$work/mount" CODEXFOLD_NATIVE_FSKIT_NATIVE_ROOT="$work/native" \
  CODEXFOLD_NATIVE_FSKIT_RESOURCE="$resource" CODEXFOLD_NATIVE_FSKIT_UNSIGNED=1 "$work/mountfs.test" -test.run '^TestNativeFSKitMounted' -test.count=1 -test.v -test.timeout 8m) || status=1
if [[ $status != 0 ]]; then
  /usr/bin/log show --start "$started" --style compact --predicate 'subsystem BEGINSWITH "vip.jstar.codexfold" AND NOT eventMessage BEGINSWITH "lookup failed"' | tail -30
fi
umount "$work/mount" || status=1
kill "$service"
wait "$service" || { echo "the service ended with an error: $(tail -1 "$work/serve.log")" >&2; status=1; }
exit $status
