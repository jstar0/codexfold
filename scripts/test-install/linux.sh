# What scripts/test-install.sh asks of Linux: fuse3 and a systemd user session.

unit=com.codexfold.fs.service
unit_file="$HOME/.config/systemd/user/$unit"

refuse_existing_service() {
  [[ ! -e "$unit_file" ]] || { echo "a CodexFold service is already installed: $unit_file" >&2; exit 1; }
}
service_pid() { systemctl --user show -P MainPID "$unit"; } # 0 while it is not running
kill_process() { kill -KILL "$1"; }
is_mounted() { mountpoint -q "$1"; }
show_service() { systemctl --user status "$unit" --no-pager 2>&1 | tail -n 20; }
remove_service() {
  systemctl --user disable --now "$unit" >/dev/null 2>&1
  fusermount3 -uz "$CODEX_HOME/fold-fs" 2>/dev/null
  rm -f "$unit_file"
  systemctl --user daemon-reload >/dev/null 2>&1
}
