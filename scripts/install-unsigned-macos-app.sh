#!/usr/bin/env bash
# Builds the App of a checkout and lets macOS start it without the signature of
# a paid developer. That works only on a throw-away Mac with System Integrity
# Protection off, like GitHub's.
#
#   install-unsigned-macos-app.sh [checkout] [codexfold to put into the App] [folder for the App]
#
# That codexfold installs the App only if it was built with -tags unsigned_app.
set -euo pipefail

[[ "${GITHUB_ACTIONS:-}" == true ]] || { echo "this changes the Mac it runs on; it is meant for GitHub's machines" >&2; exit 1; }
root=$(cd "${1:-$(dirname "$0")/..}" && pwd)
work=$(mktemp -d)
app=${3:-$HOME/Applications}/CodexFoldFSKit.app
module=$app/Contents/Extensions/CodexFoldFSKitModule.appex
source=$root/platform/darwin/fskit
settings="$HOME/Library/Group Containers/group.com.apple.fskit.settings"
mkdir -p "$settings" "$HOME/Applications"
sw_vers

if ! xcodebuild -project "$source/CodexFoldFSKit.xcodeproj" -scheme CodexFoldFSKit -configuration Release \
  -derivedDataPath "$work/build" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO \
  build > "$work/build.log" 2>&1; then
  grep -E "error:" "$work/build.log" | sort -u | head -40
  exit 1
fi
ditto "$work/build/Build/Products/Release/CodexFoldFSKit.app" "$app"

# macOS never starts a program that has this entitlement without a paid
# signature, and does not ask for it where System Integrity Protection is off.
cp "$source/Extension/CodexFoldFSKitModule.entitlements" "$work/module.entitlements"
/usr/libexec/PlistBuddy -c "Delete :com.apple.developer.fskit.fsmodule" "$work/module.entitlements"
codesign --force --sign - --entitlements "$work/module.entitlements" "$module"
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app/Contents/MacOS/CodexFoldIncidentMonitor"
if [[ -n "${2:-}" ]]; then
  mkdir -p "$app/Contents/Helpers"
  cp "$2" "$app/Contents/Helpers/codexfold"
  codesign --force --sign - "$app/Contents/Helpers/codexfold"
fi
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app"
id=$(plutil -extract CFBundleIdentifier raw "$module/Contents/Info.plist")
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f -R -trusted "$app"
sleep 3
pluginkit -e use -p com.apple.fskit.fsmodule -i "$id"
/usr/libexec/PlistBuddy -c "Clear array" -c "Add :0 string $id" "$settings/enabledModules.plist"
sudo killall -9 fskitd fskit_agent 2>/dev/null || true
