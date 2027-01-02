#!/usr/bin/env bash
# kde.sh IMAGE SHA256: Fedora with KDE Plasma, somebody who signs in, and what they see.
source "$(dirname "${BASH_SOURCE[0]}")/vm.sh"
sudo apt-get update -q >/dev/null; sudo apt-get install -yq netpbm >/dev/null
mkdir -p shots; number=0
shot() { sleep "${2:-2}"; number=$((number + 1)); monitor "screendump $vm/shot.ppm"; sleep 1; sudo chmod a+r "$vm/shot.ppm"; pnmtopng "$vm/shot.ppm" > "shots/$(printf %02d $number)-$1.png" 2>/dev/null; echo "picture $number $1"; }
key() { for one in "$@"; do monitor "sendkey $one"; sleep 0.4; done; }
session() { guest "export XDG_RUNTIME_DIR=/run/user/\$(id -u); $1"; }
ready() { # until the desktop is there
  for _ in $(seq 1 120); do if session 'pgrep -u person plasmashell >/dev/null && busctl --user list | grep -q org.kde.StatusNotifierWatcher' 2>/dev/null; then sleep 12; return 0; fi; sleep 1; done
  echo "no desktop"; guest 'sudo journalctl -b --no-pager | tail -60'; return 1
}
tray() { session 'busctl --user get-property org.kde.StatusNotifierWatcher /StatusNotifierWatcher org.kde.StatusNotifierWatcher RegisteredStatusNotifierItems; ps -eo pid,args | grep "[c]odexfold-app" || echo "no app runs"; busctl --user list | grep -o "org.kde.StatusNotifierItem-[0-9]*-1" || echo "no symbol registered"'; }
MEMORY=10240 create "$1" "$2"
say "KDE"
guest 'sudo dnf -y install @kde-desktop-environment fuse3 python3' > "$vm/packages.log" 2>&1 || guest 'sudo dnf -y install @kde-desktop fuse3 python3' > "$vm/packages.log" 2>&1 || { tail -30 "$vm/packages.log"; exit 1; }
guest 'sudo mkdir -p /etc/sddm.conf.d /etc/plasmalogin.conf.d; printf "[Autologin]\nUser=person\nSession=plasma.desktop\n" | sudo tee /etc/sddm.conf.d/auto.conf /etc/plasmalogin.conf.d/auto.conf >/dev/null
  mkdir -p ~/.config; printf "[General]\nLastSeenVersion=99.0.0\n" > ~/.config/plasma-welcomerc; printf "[Daemon]\nAutolock=false\nLockOnResume=false\n" > ~/.config/kscreenlockerrc; printf "[AC][Display]\nTurnOffDisplayWhenIdle=false\nDimDisplayWhenIdle=false\n" > ~/.config/powerdevilrc
  ls /usr/lib/systemd/system | grep -i "sddm\|plasmalogin"; for one in plasmalogin sddm; do sudo systemctl enable --force $one 2>/dev/null && break; done; sudo systemctl set-default graphical.target
  rpm -q plasma-desktop plasma-workspace webkit2gtk4.1 webkit2gtk4.0 fuse3; sudo setenforce 1; getenforce'
restart; ready; shot desktop 5
session 'systemctl --user show-environment | grep -i "WAYLAND_DISPLAY\|XDG_CURRENT\|XDG_SESSION_TYPE"; echo "RESULT $(rpm -q plasma-workspace)"'
git archive HEAD bench | guest 'mkdir -p repo && tar -x -C repo'
guest 'mkdir -p download'
scp -q -i "$vm/key" -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null new/* person@127.0.0.1:download/
guest 'mkdir -p ~/.codex && printf "model = \"test\"\n" > ~/.codex/config.toml && python3 repo/bench/machine.py make && python3 repo/bench/machine.py same ordinary'
crashes() { say "crashes $1"; guest 'date; sudo coredumpctl list --no-pager 2>&1 | tail -5; sudo coredumpctl info --no-pager 2>/dev/null | grep -A28 "Stack trace of thread" | head -30'; }
crashes "before CodexFold ever ran"
say "the window, opened from the download folder"
open() { session 'systemd-run --user --collect --quiet --working-directory=$HOME/download ~/download/codexfold-app'; }
if guest '! rpm -q webkit2gtk4.1 >/dev/null'; then
  open; shot no-webkit 1; shot no-webkit-later 8; tray
  session '~/download/codexfold-app quit' || true
  guest 'sudo dnf -y install webkit2gtk4.1' >> "$vm/packages.log" 2>&1
  echo "RESULT WebKitGTK had to be installed"
fi
open; shot first-window 10; tray
key tab tab tab; shot tab 1; key ret; shot after-enter 5; shot setting-up 25; shot set-up 40
tray
session 'export | grep XDG; for one in ~/.config/plasmarc ~/.config/kdedefaults/plasmarc /etc/xdg/plasmarc /usr/share/kde-settings/kde-profile/default/xdg/plasmarc; do echo "-- $one"; cat $one; done; ls /usr/share/plasma/desktoptheme; grep -A8 "Colors:Window\]" /usr/share/plasma/desktoptheme/*/colors | grep Normal; ls /usr/share/plasma/look-and-feel' || true
session 'systemd-run --user --collect --quiet -p StandardOutput=file:$HOME/changes.txt busctl --user monitor --match "interface='"'"'org.kde.kconfig.notify'"'"'"' || echo "changes are not watched"
for style in default breeze-light breeze-dark; do session "systemd-run --user --quiet --wait --pipe plasma-apply-desktoptheme $style" || true; shot "style-$style" 4; done
for theme in org.kde.breeze.desktop org.kde.breezedark.desktop org.kde.breezetwilight.desktop; do session "systemd-run --user --quiet --wait --pipe plasma-apply-lookandfeel -a $theme" || true; shot "theme-$theme" 8; done
session 'grep -a "Path=\|STRING" ~/changes.txt | head -40; head -5 ~/.config/plasmarc ~/.config/kdedefaults/plasmarc' || true
session 'ls ~/.local/bin; ls -l ~/.codex | head; cat ~/.config/autostart/codexfold.desktop; python3 repo/bench/machine.py same "after the window"'
crashes "after turning it on"
say "restart"
restart; ready; shot after-restart 3; tray
session 'python3 repo/bench/machine.py same "after the restart"; systemctl --user --no-pager status "app-codexfold@autostart.service" | head -5'
say "the window again, from the app list"
session 'systemd-run --user --collect --quiet ~/.local/bin/codexfold-app'; shot window-after-restart 8
session 'item=$(busctl --user list | grep -o "org.kde.StatusNotifierItem-[0-9]*-1" | head -1); busctl --user call $item /StatusNotifierItem/Menu com.canonical.dbusmenu GetLayout iias 0 -- -1 0'
say "remove the app"
# The symbol is the one left of the loudspeaker. A click with the right button opens its menu.
pointer() { monitor "mouse_move $(( $1 * 32767 / 1280 )) $(( $2 * 32767 / 800 ))"; sleep 0.5; monitor "mouse_button $3"; sleep 0.2; monitor "mouse_button 0"; }
pointer 1012 769 2; shot menu 2; key esc; pointer 1012 769 4; shot menu-other-button 2; key esc
session 'python3 repo/bench/machine.py same "after the menu"' || true
session '~/.local/bin/codexfold-app remove'; restart; ready; shot removed 3; tray
guest 'sudo ausearch -m avc,user_avc,selinux_err -i 2>&1 | grep -i "codexfold\|fuse" | tail -20 || true'
crashes "at the end"
