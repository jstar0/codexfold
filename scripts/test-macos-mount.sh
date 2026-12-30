#!/usr/bin/env bash
# Builds the App, mounts it and runs the tests that need a real mount. For a
# throw-away Mac with System Integrity Protection off, like GitHub's: only there
# does macOS start the extension without the signature of a paid developer.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo "this test changes the Mac it runs on; it is meant for GitHub's machines" >&2; exit 1; }
work=$HOME/codexfold-mount-test
app=$HOME/Applications/CodexFoldFSKit.app
module=$app/Contents/Extensions/CodexFoldFSKitModule.appex
source=$root/platform/darwin/fskit
resource="$HOME/Library/Group Containers/group.vip.jstar.codexfold/mount-test"
settings="$HOME/Library/Group Containers/group.com.apple.fskit.settings"
mkdir -p "$work/home/sessions" "$work/native" "$work/mount" "$resource" "$settings" "$HOME/Applications"
sw_vers

(cd "$root" && go build -o "$work/codexfold" ./cmd/codexfold && go test -c -o "$work/mountfs.test" ./internal/mountfs) &
if ! xcodebuild -project "$source/CodexFoldFSKit.xcodeproj" -scheme CodexFoldFSKit -configuration Release \
  -derivedDataPath "$work/build" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO \
  build > "$work/build.log" 2>&1; then
  grep -E "error:" "$work/build.log" | sort -u | head -40
  exit 1
fi
wait %1
ditto "$work/build/Build/Products/Release/CodexFoldFSKit.app" "$app"

# macOS never starts a program that has this entitlement without a paid
# signature, and does not ask for it where System Integrity Protection is off.
cp "$source/Extension/CodexFoldFSKitModule.entitlements" "$work/module.entitlements"
/usr/libexec/PlistBuddy -c "Delete :com.apple.developer.fskit.fsmodule" "$work/module.entitlements"
codesign --force --sign - --entitlements "$work/module.entitlements" "$module"
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app/Contents/MacOS/CodexFoldIncidentMonitor"
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app"
id=$(plutil -extract CFBundleIdentifier raw "$module/Contents/Info.plist")
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f -R -trusted "$app"
sleep 3
pluginkit -e use -p com.apple.fskit.fsmodule -i "$id"
/usr/libexec/PlistBuddy -c "Clear array" -c "Add :0 string $id" "$settings/enabledModules.plist"
sudo killall -9 fskitd fskit_agent 2>/dev/null || true

"$work/codexfold" fs serve --apply --canonical-namespace --frontend native-fskit --codex-home "$work/home" --store "$work/store" \
  --mount "$work/mount" --native-root "$work/native" --fskit-resource "$resource" > "$work/serve.log" 2>&1 &
service=$!
for _ in $(seq 60); do [[ -S "$resource/daemon.sock" ]] && break; sleep 0.5; done
started=$(date "+%Y-%m-%d %H:%M:%S")
if ! perl -e 'alarm 90; exec @ARGV' mount -F -t codexfoldnative "$resource" "$work/mount"; then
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
