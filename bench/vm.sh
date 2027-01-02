# Host side: a virtual machine with a Linux from IMAGE, which really restarts and loses its power.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd) vm=$HOME/vm
say() { printf '\n==== %s\n' "$*"; }
guest() { ssh -q -i "$vm/key" -p 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=5 -o ServerAliveInterval=5 -o ServerAliveCountMax=6 "${as:-person}@127.0.0.1" "$@"; }
monitor() { echo "$*" | sudo socat - "UNIX-CONNECT:$vm/monitor" >/dev/null; }
wait_guest() { for _ in $(seq 1 150); do if guest true 2>/dev/null; then return 0; fi; sleep 1; done; tail -50 "$vm/serial.log"; return 1; }
create() {
  sudo apt-get update -q >/dev/null; sudo apt-get install -yq qemu-system-x86 qemu-utils cloud-image-utils socat >/dev/null
  mkdir -p "$vm"; ssh-keygen -q -t ed25519 -N '' -f "$vm/key"
  curl -fsSL --retry 3 "$1" -o "$vm/disk.qcow2"
  echo "$2  $vm/disk.qcow2" | sha256sum -c
  qemu-img resize -q "$vm/disk.qcow2" 40G
  cat > "$vm/user-data" <<EOF
#cloud-config
users:
  - name: person
    sudo: ALL=(ALL) NOPASSWD:ALL
    shell: /bin/bash
    lock_passwd: true
    ssh_authorized_keys: ["$(cat "$vm/key.pub")"]
EOF
  cloud-localds "$vm/seed.img" "$vm/user-data"
  # cache=none: what the guest asked to be on the disk is there after a power cut, and nothing else has to be.
  sudo qemu-system-x86_64 -enable-kvm -cpu host -smp 4 -m "${MEMORY:-8192}" -daemonize \
    -drive file="$vm/disk.qcow2",if=virtio,cache=none -drive file="$vm/seed.img",if=virtio,format=raw \
    -nic user,model=virtio-net-pci,hostfwd=tcp:127.0.0.1:2222-:22 \
    -device virtio-vga,xres=1280,yres=800 -display none -device virtio-tablet -serial "file:$vm/serial.log" -monitor "unix:$vm/monitor,server,nowait" -qmp "unix:$vm/qmp,server,nowait"
  wait_guest
  guest 'sudo cloud-init status --wait >/dev/null; true'
}
boot_id() { guest cat /proc/sys/kernel/random/boot_id; }
after_boot() { # OLD-ID
  for _ in $(seq 1 200); do
    now=$(boot_id 2>/dev/null || true)
    if [[ -n "$now" && "$now" != "$1" ]]; then return 0; fi
    sleep 0.5
  done
  echo "the machine did not come back"; return 1
}
restart() { local old; old=$(boot_id); guest 'sudo systemctl reboot' || true; after_boot "$old"; }
power_cut() { local old=$1; monitor system_reset; after_boot "$old"; }
