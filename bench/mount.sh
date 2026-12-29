#!/usr/bin/env bash
# Builds the App on a throw-away Mac without a paid signature, mounts it and
# runs the tests that need a real mount. Only for a machine with SIP off.
set -uo pipefail
what=${1:-tests}
root=$(cd "$(dirname "$0")/.." && pwd)
log() { printf '\n=== %s (%s)\n' "$1" "$(date -u +%H:%M:%S)"; }
id=vip.jstar.codexfold.fskitprofileprobe
group="$HOME/Library/Group Containers/group.vip.jstar.codexfold"
out=$HOME/cf; mkdir -p "$out"
sw_vers; xcodebuild -version

log build
[ "$what" = crash ] || [ "$what" = away ] && { python3 "$root/bench/notes.py" "$root" || exit 1; }
{ [ "$what" = busy ] || [ "$what" = holders ] || [ "$what" = replace ]; } && { if [ "${3:-}" = old ]; then (cd "$root/bench/old" && tar cf - .) | tar xf - -C "$root"; fi; python3 "$root/bench/busynotes.py" "$root" || exit 1; }
# away ERRNO: the extension answers with another error while the service is away.
[ "$what" = away ] && sed -i '' "s/POSIXError(\.EAGAIN)/POSIXError(.${2:-EAGAIN})/" "$root/platform/darwin/fskit/Extension/ProfileModule.swift" && grep -c "POSIXError(.${2:-EAGAIN})" "$root/platform/darwin/fskit/Extension/ProfileModule.swift"
(cd "$root" && go build -o "$out/codexfold" ./cmd/codexfold) &
(cd "$root/platform/darwin/fskit" && xcodebuild -project CodexFoldFSKit.xcodeproj -scheme CodexFoldFSKit -configuration Release \
  -derivedDataPath "$out/dd" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO build > "$out/build.log" 2>&1) || { grep -E "error:|warning:" "$out/build.log" | sort -u | head -40; exit 1; }
wait
grep -E "warning:" "$out/build.log" | sort -u | head
app="$HOME/Applications/CodexFoldFSKit.app"; mkdir -p "$HOME/Applications"
ditto "$out/dd/Build/Products/Release/CodexFoldFSKit.app" "$app"
module="$app/Contents/Extensions/CodexFoldFSKitModule.appex"
# The system refuses this entitlement without a paid signature. Nothing asks
# for it later when the module starts without it.
cp "$root/platform/darwin/fskit/Extension/CodexFoldFSKitModule.entitlements" "$out/module.entitlements"
/usr/libexec/PlistBuddy -c "Delete :com.apple.developer.fskit.fsmodule" "$out/module.entitlements"
codesign --force --sign - --entitlements "$out/module.entitlements" "$module"
codesign --force --sign - --entitlements "$root/platform/darwin/fskit/CodexFoldFSKit.entitlements" "$app/Contents/MacOS/CodexFoldIncidentMonitor"
codesign --force --sign - --entitlements "$root/platform/darwin/fskit/CodexFoldFSKit.entitlements" "$app"
codesign --verify --deep --strict "$app" && echo signed

log register
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f -R -trusted "$app"
sleep 3
pluginkit -e use -p com.apple.fskit.fsmodule -i $id.module; pluginkit -mAv -p com.apple.fskit.fsmodule
settings="$HOME/Library/Group Containers/group.com.apple.fskit.settings"; mkdir -p "$settings"; ls -la "$settings"
/usr/libexec/PlistBuddy -c "Clear array" -c "Add :0 string $id.module" "$settings/enabledModules.plist"; plutil -p "$settings/enabledModules.plist"
sudo killall -9 fskitd fskit_agent 2>/dev/null; sleep 2

if [ "$what" = crash ]; then
  log crash
  cd "$out" && python3 -u "$root/bench/crash.py" "$out/codexfold" "$2" "$3" "$group/c" "$4"; exit $?
fi

log serve
w=$out/w
if [ "$what" = full ]; then
  hdiutil create -size 200m -fs APFS -volname CFSmall "$out/small.dmg" >/dev/null && hdiutil attach -owners on "$out/small.dmg" | tail -1; sudo chown "$(id -u):$(id -g)" /Volumes/CFSmall; w=/Volumes/CFSmall/w
fi
 res="$group/t"; mkdir -p "$w/home/sessions" "$w/native" "$w/mount" "$res"
nohup "$out/codexfold" fs serve --apply --canonical-namespace --frontend native-fskit --codex-home "$w/home" --store "$w/store" --mount "$w/mount" --native-root "$w/native" --fskit-resource "$res" $([ "$what" = resume ] && echo --enrollment-interval 2s --enrollment-stable-for 1s) > "$out/serve.log" 2>&1 &
for i in $(seq 1 40); do [ -S "$res/daemon.sock" ] && break; sleep 0.5; done
ls -la "$res"; tail -5 "$out/serve.log"

log mount
start=$(date "+%Y-%m-%d %H:%M:%S")
perl -e 'alarm 60; exec @ARGV' mount -F -t codexfoldnative "$res" "$w/mount"; code=$?
echo "mount exit $code"; mount | grep -i codexfold
if [ $code -ne 0 ]; then
  /usr/bin/log show --start "$start" --style compact --info --predicate 'process == "fskitd" OR process == "fskit_agent" OR process == "amfid" OR process CONTAINS "CodexFold" OR process == "lsd" OR (process == "kernel" AND (eventMessage CONTAINS "AMFI" OR eventMessage CONTAINS "Sandbox" OR eventMessage CONTAINS "lifs"))' | tail -80 | cut -c1-330
  exit 1
fi

if [ "$what" = full ]; then log full; python3 -u "$root/bench/full.py" "$w/mount" "$w/native" /Volumes/CFSmall; code=$?; tail -20 "$out/serve.log"; exit $code; fi
if [ "$what" = away ]; then
  log away; begin=$(date "+%Y-%m-%d %H:%M:%S"); cd "$out"; python3 -u "$root/bench/away.py" "$out/codexfold" "$w" "$res"; code=$?
  /usr/bin/log show --info --style compact --start "$begin" --predicate 'subsystem == "vip.jstar.codexfold.fskitprofileprobe.module"' | grep "NOTE\|failed" | cut -c12-24,60-330 | tail -150; exit $code
fi
if [ "$what" = busy ] || [ "$what" = holders ] || [ "$what" = replace ]; then
  log "$what"; python3 -u "$root/bench/$what.py" "$w/mount" "${2:-60}"; code=$?
  grep -a "BUSY" "$out/serve.log" | head -40; echo "RESULT busy answers of the service: $(grep -a -c BUSY "$out/serve.log")"
  /usr/bin/log show --info --style compact --start "$start" --predicate 'subsystem == "vip.jstar.codexfold.fskitprofileprobe.module"' | grep NOTE > "$out/notes.log"
  echo "RESULT files the App itself still had open before deleting: $(grep -c "NOTE own" "$out/notes.log")"; grep "NOTE remove" "$out/notes.log" | cut -c12-24,60-420 | head -30; grep "NOTE own" "$out/notes.log" | cut -c12-24,60-420 | head -12; exit $code
fi
if [ "$what" = restart ]; then log restart; (cd "$root" && go build -o "$out/identity" ./bench/identity) || exit 1; cd "$out"; python3 -u "$root/bench/restart.py" "$out/codexfold" "$w" "$res" "${2:-20}"; exit $?; fi
if [ "$what" = resume ]; then log resume; npm install --global @openai/codex@0.177.3 >/dev/null 2>&1; which zstd >/dev/null || brew install zstd >/dev/null 2>&1; cd "$out"; python3 -u "$root/bench/resume.py" "$out/codexfold" "$w" "$res"; exit $?; fi
if [ "$what" = caches ]; then log caches; python3 -u "$root/bench/caches.py" "$w/mount" "$w/native"; exit $?; fi
log tests
cd "$root" && CODEXFOLD_NATIVE_FSKIT_MOUNT="$w/mount" CODEXFOLD_NATIVE_FSKIT_NATIVE_ROOT="$w/native" CODEXFOLD_NATIVE_FSKIT_RESOURCE="$res" \
  go test ./internal/mountfs -run '^TestNativeFSKitMounted' -count=1 -v -timeout 6m 2>&1 | tail -150
log end
umount "$w/mount"; echo "umount $?"
