#!/usr/bin/env bash
# Usage: build-windows-setup.sh VERSION amd64|arm64 OUTPUT.exe [PROGRAMS]
#
# Builds the Windows setup: one file with the programs of CodexFold and the
# unmodified installer of WinFsp, whose license allows that (see
# scripts/licenses/winfsp.txt). It runs on any system. PROGRAMS is a folder with
# programs that are built, and signed, already; without it they are built here.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
version=${1:?version} arch=${2:?amd64 or arm64} output=${3:?output} programs=${4:-}

winfsp=https://github.com/winfsp/winfsp/releases/download/v2.2/winfsp-2.2.26323.msi
winfsp_sha256=36ce01f9eedbbe6842b7fb4bedc79d7d4f71983e8aceb6877b46a07b331c7e19

export CGO_ENABLED=0 GOOS=windows GOARCH=$arch
work=$(mktemp -d)
payload=cmd/codexfold-setup/payload
resources=resources_windows_$arch.syso
clean() { rm -rf "$work"; rm -f "$payload"/*.gz cmd/*/"$resources"; }
trap clean EXIT
rm -f "$payload"/*.gz

msi=${WINFSP_MSI:-$work/winfsp.msi}
[[ -e "$msi" ]] || curl -fsSL --retry 3 -o "$msi" "$winfsp"
echo "$winfsp_sha256  $msi" | sha256sum --check --quiet

# describe PACKAGE NAME: its icon, name, version and manifest
describe() { GOOS='' GOARCH='' go run ./scripts/winres -arch "$arch" -version "$version" -name "$2" -out "cmd/$1/$resources"; }
build() { go build -trimpath -ldflags "-s -w $3" -o "$work/$1" "./cmd/$2"; }
if [[ -n "$programs" ]]; then
  cp "$programs"/codexfold{,-service,-app}.exe "$work/"
else
  describe codexfold "CodexFold commands"
  describe codexfold-service "CodexFold service"
  describe codexfold-app CodexFold
  build codexfold.exe codexfold "-X github.com/jstar0/codexfold/internal/cli.Version=$version"
  build codexfold-service.exe codexfold-service -H=windowsgui
  build codexfold-app.exe codexfold-app "-H=windowsgui -X main.Version=$version"
fi
describe codexfold-setup "CodexFold uninstaller"
build codexfold-uninstall.exe codexfold-setup "-H=windowsgui -X main.Version=$version"

for program in codexfold codexfold-service codexfold-app codexfold-uninstall; do
  gzip -9nc "$work/$program.exe" > "$payload/$program.exe.gz"
done
{
  cat LICENSE NOTICE
  printf '\n%s\n\n' "The setup of CodexFold installs WinFsp, https://github.com/winfsp/winfsp, under this license:"
  cat scripts/licenses/winfsp.txt
  GOOS='' GOARCH='' go run scripts/third-party-licenses.go "$work/libraries.txt"
  cat "$work/libraries.txt"
} | gzip -9nc > "$payload/LICENSES.txt.gz"
gzip -9nc "$msi" > "$payload/winfsp.msi.gz"
describe codexfold-setup "CodexFold setup"
build setup.exe codexfold-setup "-H=windowsgui -X main.Version=$version"
mkdir -p "$(dirname "$output")"
mv "$work/setup.exe" "$output"
