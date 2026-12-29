#!/usr/bin/env bash
# Prepare the FSKit module for the kill test on a disposable GitHub Mac.
# The release has a command-line archive, but no downloadable App yet.
set -euo pipefail
[[ "$GITHUB_ACTIONS" == true && "$RUNNER_ENVIRONMENT" == github-hosted && "$RUNNER_OS" == macOS ]]
root="$PWD/candidate"
source="$root/platform/darwin/fskit"
work="$RUNNER_TEMP/release-app"
app="$HOME/Applications/CodexFoldFSKit.app"
module="$app/Contents/Extensions/CodexFoldFSKitModule.appex"
settings="$HOME/Library/Group Containers/group.com.apple.fskit.settings"
mkdir -p "$work" "$settings" "$HOME/Applications"
[[ ! -e "$app" ]]

if ! xcodebuild -project "$source/CodexFoldFSKit.xcodeproj" -scheme CodexFoldFSKit -configuration Release \
  -derivedDataPath "$work/build" CODE_SIGNING_ALLOWED=NO CODE_SIGNING_REQUIRED=NO CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO \
  build > "$work/build.log" 2>&1; then
  grep -E 'error:' "$work/build.log" | sort -u | head -40
  exit 1
fi
ditto "$work/build/Build/Products/Release/CodexFoldFSKit.app" "$app"

# The hosted runner permits an ad-hoc test signature. It has no paid
# developer account and the module cannot claim the distribution entitlement.
cp "$source/Extension/CodexFoldFSKitModule.entitlements" "$work/module.entitlements"
/usr/libexec/PlistBuddy -c "Delete :com.apple.developer.fskit.fsmodule" "$work/module.entitlements"
codesign --force --sign - --entitlements "$work/module.entitlements" "$module"
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app/Contents/MacOS/CodexFoldIncidentMonitor"
codesign --force --sign - --entitlements "$source/CodexFoldFSKit.entitlements" "$app"
codesign --verify --deep --strict "$app"

id=$(plutil -extract CFBundleIdentifier raw "$module/Contents/Info.plist")
/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister -f -R -trusted "$app"
sleep 3
pluginkit -e use -p com.apple.fskit.fsmodule -i "$id"
/usr/libexec/PlistBuddy -c "Clear array" -c "Add :0 string $id" "$settings/enabledModules.plist"
sudo killall -9 fskitd fskit_agent 2>/dev/null || true
