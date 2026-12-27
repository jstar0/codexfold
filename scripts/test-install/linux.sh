# What scripts/test-install.sh asks of Linux: fuse3 and a systemd user session.

unit=com.codexfold.fs.service
unit_file="$HOME/.config/systemd/user/$unit"
program="$HOME/.local/bin/codexfold" # where setting up puts it when it comes from elsewhere

refuse_existing_service() {
  local path
  for path in "$unit_file" "$program"; do
    [[ ! -e "$path" ]] || { echo "CodexFold is already installed: $path" >&2; exit 1; }
  done
}
service_pid() { systemctl --user show -P MainPID "$unit"; } # 0 while it is not running
kill_process() { kill -KILL "$1"; }
is_mounted() { mountpoint -q "$1"; }
show_service() { systemctl --user status "$unit" --no-pager 2>&1 | tail -n 20; }
show_programs() { ps -eo pid,ppid,etime,args; }
remove_service() {
  systemctl --user disable --now "$unit" >/dev/null 2>&1
  fusermount3 -uz "$CODEX_HOME/fold-fs" 2>/dev/null
  rm -f "$unit_file" "$program"
  systemctl --user daemon-reload >/dev/null 2>&1
}
