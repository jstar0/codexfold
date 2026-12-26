#!/usr/bin/env bash
# Usage: test-setup.sh OLD-SETUP.exe NEW-SETUP.exe
#
# Installs CodexFold with the setup like a person does, folds made-up sessions,
# updates and removes it, and compares every file after each step. Then it does
# it again on a computer that has WinFsp already. Run it under Git Bash with
# administrator rights on a computer without CodexFold and WinFsp, such as a CI
# machine: it installs and removes both.
set -euo pipefail
old=$(realpath "${1:?old setup}") new=$(realpath "${2:?new setup}")
winfsp='HKLM\SOFTWARE\WOW6432Node\WinFsp' setting=MountUseMountmgrFromFSD
programs="$LOCALAPPDATA/Programs/CodexFold"
listed='HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexFold'
work=$(mktemp -d)
export CODEX_HOME="$(cygpath -w "$work")\\codex" MSYS_NO_PATHCONV=1
expected="$work/expected"

step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAILED: $*" >&2; cat "$TEMP/codexfold-setup.log" >&2 || true; exit 1; }
has() { reg query "$@" >/dev/null 2>&1; }
same() { diff -r "$expected/sessions" "$CODEX_HOME/sessions/" && diff -r "$expected/archived_sessions" "$CODEX_HOME/archived_sessions/"; }
folded() { find "$CODEX_HOME/fold-store/fs/sessions" -name state.json 2>/dev/null | wc -l; }
wait_for() { for _ in $(seq 1 240); do if "$@"; then return 0; fi; sleep 0.5; done; return 1; }
version() { "$programs/codexfold.exe" --version; }

has "$winfsp" && fail "this computer has WinFsp"
[[ -e "$USERPROFILE/.codexfold" || -e "$programs" ]] && fail "this computer has CodexFold"

sessions() {
  rm -rf "$CODEX_HOME" "$expected"
  mkdir -p "$CODEX_HOME/sessions/2026/01/02" "$CODEX_HOME/archived_sessions" "$expected"
  for i in 1 2 3; do
    for line in $(seq 1 3000); do printf '{"type":"response_item","ordinal":%d,"text":"made up, line %d"}\n' "$line" "$line"; done > "$CODEX_HOME/sessions/2026/01/02/rollout-$i.jsonl"
    echo "{\"only\":$i}" >> "$CODEX_HOME/sessions/2026/01/02/rollout-$i.jsonl"
  done
  head -c 700000 /dev/urandom > "$CODEX_HOME/archived_sessions/unknown.v9"
  cp -a "$CODEX_HOME/sessions" "$CODEX_HOME/archived_sessions" "$expected/"
  printf '# made up\r\nmodel = "test"\r\n' | tee "$expected/config.toml" > "$CODEX_HOME/config.toml"
  touch -d '2 hours ago' "$CODEX_HOME/sessions/2026/01/02/"* "$CODEX_HOME/archived_sessions/"*
}
install_and_fold() {
  "$old" --quiet || fail "install"
  [[ -L "$CODEX_HOME/sessions" ]] || fail "the sessions do not lead into the mount"
  same
  has "$listed" || fail "not in the list of apps"
  grep -q '^local_thread_store_compression = false' "$CODEX_HOME/config.toml" || fail "the compression of Codex is still on"
  # The same service, only quicker at folding.
  "$programs/codexfold.exe" fs service install --apply --canonical-namespace --enrollment-interval 2s --enrollment-stable-for 1s --enrollment-batch-size 4 >/dev/null
  all_folded() { [[ $(folded) -eq 4 ]]; }
  wait_for all_folded || fail "folded $(folded) of 4"
  same
}
remove() {
  "$programs/codexfold-uninstall.exe" --quiet || fail "uninstall"
  gone() { [[ ! -e "$programs" ]] && ! has "$listed"; }
  wait_for gone || fail "the programs are still there"
  [[ ! -L "$CODEX_HOME/sessions" ]] || fail "sessions is still a link"
  same
  cmp "$expected/config.toml" "$CODEX_HOME/config.toml" || fail "the settings of Codex are not what they were"
  for path in "$CODEX_HOME/fold-store" "$CODEX_HOME/fold-native" "$USERPROFILE/.codexfold" "$LOCALAPPDATA/CodexFold" "$APPDATA/Microsoft/Windows/Start Menu/Programs/CodexFold.lnk"; do
    [[ ! -e "$path" ]] || fail "still there: $path"
  done
  ! schtasks /Query /TN com.codexfold.fs >/dev/null 2>&1 || fail "the task is still there"
  ! has 'HKCU\Software\Microsoft\Windows\CurrentVersion\Run' /v CodexFold || fail "it still starts at login"
  ! has 'HKLM\SOFTWARE\CodexFold' || fail "the record about WinFsp is still there"
  copies_gone() { [[ -z $(find "$TEMP" -maxdepth 1 -name 'codexfold-uninstall-*') ]]; }
  wait_for copies_gone || fail "the uninstaller left a copy of itself"
}

step "install on a computer without WinFsp"
sessions
install_and_fold
reg query "$winfsp" /v "$setting" | grep -q 0x1 || fail "WinFsp may not register mounts"
before=$(version)

step "update"
"$new" --quiet || fail "update"
[[ "$(version)" != "$before" ]] || fail "still $before"
echo "$before, then $(version)"
same
wait_for all_folded || fail "folded $(folded) of 4 after the update"

step "remove"
remove
! has "$winfsp" /v InstallDir || fail "WinFsp is still there"

step "install and remove on a computer that has WinFsp"
msi="$(cygpath -w "$work")\\winfsp.msi"
cp "${WINFSP_MSI:?the installer of WinFsp}" "$work/winfsp.msi"
msiexec /i "$msi" /qn /norestart || fail "install WinFsp"
sessions
install_and_fold
remove
has "$winfsp" /v InstallDir || fail "WinFsp of the person was removed"
! has "$winfsp" /v "$setting" || fail "the setting of WinFsp stayed on"
msiexec /x "$msi" /qn /norestart

rm -rf "$work"
printf '\nsetup: PASS\n'
