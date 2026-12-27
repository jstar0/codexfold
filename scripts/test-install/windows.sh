# What scripts/test-install.sh asks of Windows, under Git Bash: WinFsp, with its
# MountUseMountmgrFromFSD setting on, and codexfold-service.exe next to
# codexfold.exe, as in the release archive.

definition="$USERPROFILE/.codexfold/com.codexfold.fs.json"
task="com.codexfold.fs-$("$SYSTEMROOT/System32/whoami.exe" //user //fo csv //nh | tr -d '"\r' | cut -d, -f2)"

refuse_existing_service() {
  if [[ -e "$definition" ]] || schtasks //Query //TN "$task" >/dev/null 2>&1; then
    echo "a CodexFold service is already installed: $definition" >&2
    exit 1
  fi
}
service_status() { "$codexfold" fs service status --json 2>/dev/null; }
service_pid() { # 0 while it is not running
  local pid
  pid=$(service_status | sed -n 's/.*"daemon_pid": *\([0-9]*\).*/\1/p')
  echo "${pid:-0}"
}
kill_process() { taskkill //F //PID "$1"; }
is_mounted() { service_status | grep -q '"mount_healthy": *true'; }
show_service() { "$codexfold" fs service status; }
show_programs() {
  powershell -NoProfile -Command 'Get-CimInstance Win32_Process | Sort-Object CreationDate | Select-Object -Last 40 | ForEach-Object { "$($_.CreationDate) $($_.ProcessId) from $($_.ParentProcessId): $($_.Name) $($_.CommandLine)" }'
}
remove_service() {
  [[ ! -e "$definition" ]] || "$codexfold" fs service stop --apply >/dev/null 2>&1
  schtasks //Delete //F //TN "$task" >/dev/null 2>&1
  rm -f "$definition" "$definition.start"
  rmdir "$(dirname "$definition")" 2>/dev/null
}
