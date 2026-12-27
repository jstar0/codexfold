# What scripts/test-install.sh asks of Windows, under Git Bash. Still to be
# written together with the service; linux.sh shows what each one does.

unwritten() { echo "scripts/test-install/windows.sh: $1 is not written yet" >&2; exit 1; }

refuse_existing_service() { unwritten refuse_existing_service; } # also install what the mount needs
service_pid() { unwritten service_pid; }                         # 0 while it is not running
kill_process() { taskkill //F //PID "$1"; }
is_mounted() { unwritten is_mounted; }
show_service() { unwritten show_service; }
remove_service() { unwritten remove_service; }
