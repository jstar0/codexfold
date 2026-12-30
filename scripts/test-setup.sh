#!/usr/bin/env bash
# Usage: test-setup.sh OLD-SETUP.exe|--install-only NEW-SETUP.exe
#
# Installs CodexFold with the setup like a person does, folds made-up sessions,
# updates and removes it, and compares every file after each step. Then it does
# it again next to somebody else who uses CodexFold, and on a computer that has
# WinFsp already. The setup only installs; the command that turns CodexFold on
# is the one its first window runs. Run it under Git Bash with
# administrator rights on a computer without CodexFold and WinFsp, such as a CI
# machine: it installs and removes both.
set -euo pipefail
new=$(realpath "${2:?new setup}")
if [[ "$1" == --install-only ]]; then old=$new; else old=$(realpath "$1"); fi
winfsp='HKLM\SOFTWARE\WOW6432Node\WinFsp' setting=MountUseMountmgrFromFSD
programs="$LOCALAPPDATA/Programs/CodexFold"
listed='HKCU\Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexFold'
work=$(mktemp -d)
export CODEX_HOME="$(cygpath -w "$work")\\codex" MSYS_NO_PATHCONV=1
expected="$work/expected"
task="com.codexfold.fs-$("$SYSTEMROOT/System32/whoami.exe" /user /fo csv /nh | tr -d '"\r' | cut -d, -f2)"

step() { printf '\n== %s\n' "$*"; }
fail() { echo "FAILED: $*" >&2; cat "$TEMP/codexfold-setup.log" >&2 || true; exit 1; }
has() { reg query "$@" >/dev/null 2>&1; }
same() { diff -r "$expected/sessions" "$CODEX_HOME/sessions/" && diff -r "$expected/archived_sessions" "$CODEX_HOME/archived_sessions/"; }
folded() { find "$CODEX_HOME/fold-store/fs/sessions" -name state.json 2>/dev/null | wc -l; }
wait_for() { for _ in $(seq 1 240); do if "$@"; then return 0; fi; sleep 0.5; done; return 1; }
version() { "$programs/codexfold.exe" --version; }

# opening FILE: the time to open it and read 4 KB, the median of 500 times
opening() {
  powershell -NoProfile -Command '& { $times = foreach ($i in 1..500) { $clock = [Diagnostics.Stopwatch]::StartNew(); $file = [IO.File]::OpenRead($args[0]); [void]$file.Read((New-Object byte[] 4096), 0, 4096); $clock.Stop(); $file.Close(); $clock.Elapsed.TotalMilliseconds }; ($times | Sort-Object)[250].ToString("0.000 ms") }' "$(cygpath -w "$1")"
}
times() {
  powershell -NoProfile -Command "'Microsoft Defender watches files: ' + (Get-MpComputerStatus).RealTimeProtectionEnabled"
  for _ in 1 2; do
    echo "ordinary $(opening "$expected/sessions/2026/01/02/rollout-1.jsonl"), folded $(opening "$CODEX_HOME/sessions/2026/01/02/rollout-1.jsonl")"
  done
}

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
  "$1" --quiet || fail "install"
  [[ ! -L "$CODEX_HOME/sessions" && ! -e "$USERPROFILE/.codexfold" ]] || fail "it was turned on without being asked"
  same
  "$programs/codexfold.exe" setup start --apply --codex-compression-off || fail "turn on"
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
  # It returns once it is done, so nothing is waited for.
  [[ ! -e "$programs" ]] && ! has "$listed" || fail "the programs are still there"
  [[ ! -L "$CODEX_HOME/sessions" ]] || fail "sessions is still a link"
  same
  cmp "$expected/config.toml" "$CODEX_HOME/config.toml" || fail "the settings of Codex are not what they were"
  for path in "$CODEX_HOME/fold-store" "$CODEX_HOME/fold-native" "$USERPROFILE/.codexfold" "$LOCALAPPDATA/CodexFold" "$APPDATA/Microsoft/Windows/Start Menu/Programs/CodexFold.lnk"; do
    [[ ! -e "$path" ]] || fail "still there: $path"
  done
  ! schtasks /Query /TN "$task" >/dev/null 2>&1 || fail "the task is still there"
  ! has 'HKCU\Software\Microsoft\Windows\CurrentVersion\Run' /v CodexFold || fail "it still starts at login"
  [[ -n "${neighbor:-}" ]] || ! has 'HKLM\SOFTWARE\CodexFold' || fail "the record about WinFsp is still there"
  copies_gone() { [[ -z $(find "$TEMP" -maxdepth 1 -name 'codexfold-uninstall-*') ]]; }
  wait_for copies_gone || fail "the uninstaller left a copy of itself"
}

step "install on a computer without WinFsp"
sessions
install_and_fold "$old"
reg query "$winfsp" /v "$setting" | grep -q 0x1 || fail "WinFsp may not register mounts"
if [[ "$1" != --install-only ]]; then
  before=$(version)
  step "change two folded files with $before"
  for root in "$expected" "$CODEX_HOME"; do
    printf 'appended before the update\n' >> "$root/sessions/2026/01/02/rollout-1.jsonl"
    printf 'XYZ' | dd of="$root/archived_sessions/unknown.v9" bs=1 seek=16384 conv=notrunc status=none
  done
  same

  step "update"
  "$new" --quiet || fail "update"
  [[ "$(version)" != "$before" ]] || fail "still $before"
  echo "$before, then $(version)"
  same
  wait_for all_folded || fail "folded $(folded) of 4 after the update"
fi

# Only on a CI machine, because it changes a setting. It turns the protection on
# and never off, and it stays on from here, as on most computers.
step "open a session with Microsoft Defender"
if [[ "${GITHUB_ACTIONS:-}" == true ]]; then
  times
  powershell -NoProfile -Command 'Set-MpPreference -DisableRealtimeMonitoring $false; Start-Sleep 5'
  times
  same
else
  echo "skipped: this is not a CI machine"
fi

refused() {
  ! "$programs/codexfold-uninstall.exe" --quiet || fail "it was removed although $1"
  same
  wait_for all_folded || fail "folded $(folded) of 4 after it was refused"
  has "$listed" || fail "not in the list of apps any more"
}

step "refuse to remove while Codex is open"
cp "$SYSTEMROOT/System32/PING.EXE" "$work/codex.exe"
"$work/codex.exe" -n 600 127.0.0.1 >/dev/null &
codex=$!
refused "Codex is open"
kill "$codex"
wait "$codex" 2>/dev/null || true

step "refuse to remove a session that is only in the store"
only="$CODEX_HOME/only.jsonl"
printf '{"only":"copy"}\n' > "$only"
cp "$only" "$work/only.jsonl"
"$programs/codexfold.exe" fold only-copy --path "$(cygpath -w "$only")" --apply --remove-source --allow-active >/dev/null
[[ ! -e "$only" ]] || fail "the original is still there"
refused "a session is only in the store"
# A damaged record counts as well. Only a person can let these go, in the window.
echo damaged > "$CODEX_HOME/fold-store/manifests/damaged.json"
refused "the record of a session is damaged"
grep -q '^damaged$' "$TEMP/codexfold-setup.log" || fail "the damaged record was not named"
rm "$CODEX_HOME/fold-store/manifests/damaged.json"
# The service may be packing at this moment, and the command then fails once.
put_back() { "$programs/codexfold.exe" materialize only-copy >/dev/null; }
wait_for put_back || fail "the only copy did not come back"
cmp "$work/only.jsonl" "$only" || fail "the only copy came back changed"

step "remove next to somebody else who uses CodexFold"
neighbor="com.codexfold.fs-S-1-5-21-1-1-1-1234"
mkdir "$work/neighbor"
definition="$(cygpath -m "$work/neighbor")/definition.json"
printf '{"label":"com.codexfold.fs","program":"C:/codexfold.exe","arguments":["--codex-home","%s"]}' "$(cygpath -m "$work/neighbor")" > "$definition"
schtasks /Create /F /TN "$neighbor" /SC ONLOGON /TR "C:\\codexfold-service.exe $definition" >/dev/null
remove
has "$winfsp" /v InstallDir || fail "WinFsp was taken away from somebody else"
reg query "$winfsp" /v "$setting" | grep -q 0x1 || fail "the setting of WinFsp was taken away from somebody else"
schtasks /Delete /F /TN "$neighbor" >/dev/null
neighbor=

step "remove"
sessions
install_and_fold "$new"
remove
! has "$winfsp" /v InstallDir || fail "WinFsp is still there"

step "install and remove on a computer that has WinFsp"
msi="$(cygpath -w "$work")\\winfsp.msi"
cp "${WINFSP_MSI:?the installer of WinFsp}" "$work/winfsp.msi"
msiexec /i "$msi" /qn /norestart || fail "install WinFsp"
sessions
install_and_fold "$new"
remove
has "$winfsp" /v InstallDir || fail "WinFsp of the person was removed"
! has "$winfsp" /v "$setting" || fail "the setting of WinFsp stayed on"
msiexec /x "$msi" /qn /norestart

rm -rf "$work"
printf '\nsetup: PASS\n'
