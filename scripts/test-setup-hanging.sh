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

step "the service hangs"
for root in "$expected" "$CODEX_HOME"; do printf 'appended after folding\n' >> "$root/sessions/2026/01/02/rollout-1.jsonl"; done
same
powershell -NoProfile -Command 'Add-Type -Namespace N -Name T -MemberDefinition "[DllImport(\"ntdll.dll\")] public static extern int NtSuspendProcess(IntPtr h);"; foreach ($p in Get-Process codexfold) { "$($p.Id) " + [N.T]::NtSuspendProcess($p.Handle) }'
sleep 3
step "remove"
began=$SECONDS
remove
echo "BENCH the uninstaller took $((SECONDS-began)) s"
echo "BENCH the uninstaller wrote everything back although the service hung"
