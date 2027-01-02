#!/usr/bin/env bash
# Builds the App, mounts it and runs the tests that need a real mount. Only for
# GitHub's machines, see install-unsigned-macos-app.sh.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo "this test changes the Mac it runs on; it is meant for GitHub's machines" >&2; exit 1; }
work=$HOME/codexfold-mount-test
resource="$HOME/Library/Group Containers/group.vip.jstar.codexfold/mount-test"
mkdir -p "$work/home/sessions" "$work/native" "$work/mount" "$resource"

(cd "$root" && go build -o "$work/codexfold" ./cmd/codexfold) &
"$root/scripts/install-unsigned-macos-app.sh" "$root" "" /Applications
wait %1

"$work/codexfold" fs serve --apply --canonical-namespace --frontend native-fskit --codex-home "$work/home" --store "$work/store" \
  --mount "$work/mount" --native-root "$work/native" --fskit-resource "$resource" > "$work/serve.log" 2>&1 &
service=$!
for _ in $(seq 60); do [[ -S "$resource/daemon.sock" ]] && break; sleep 0.5; done
mkdir -p "$root/pictures"
python3 -u "$root/scripts/copies.py" "$resource" "$work/mount" "$root/pictures" || failed=1
umount "$work/mount" || true; kill "$service"; tail -5 "$work/serve.log"
exit "${failed:-0}"
