#!/usr/bin/env bash
# The Windows setup and its installation test use the same WinFsp package.
set -euo pipefail
msi=${1:?where to put the installer}
winfsp=https://github.com/winfsp/winfsp/releases/download/v2.2/winfsp-2.2.26323.msi
winfsp_sha256=36ce01f9eedbbe6842b7fb4bedc79d7d4f71983e8aceb6877b46a07b331c7e19
[[ -e "$msi" ]] || curl -fsSL --retry 3 -o "$msi" "$winfsp"
echo "$winfsp_sha256  $msi" | sha256sum --check --quiet
