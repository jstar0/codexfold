#!/usr/bin/env bash
# other-linux.sh IMAGE SHA256 INSTALL-COMMAND
source "$(dirname "${BASH_SOURCE[0]}")/vm.sh"
create "$1" "$2"
say "the system"
guest '. /etc/os-release; echo "RESULT $PRETTY_NAME, kernel $(uname -r), $(systemctl --version | head -1), home on $(stat -f -c %T ~), SELinux $(getenforce 2>/dev/null || echo none), fusermount3 $(command -v fusermount3 || echo none)"'
git archive HEAD scripts bench cmd internal go.mod go.sum | guest 'mkdir -p repo && tar -x -C repo'
guest 'mkdir -p old new'
scp -q -i "$vm/key" -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null old/* person@127.0.0.1:old/
scp -q -i "$vm/key" -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null new/* person@127.0.0.1:new/
tar -C "$(go env GOROOT)" -cz . | guest 'mkdir go && tar -xz -C go'
say "what it says before anything is installed"
guest 'new/codexfold setup status --json' || true
guest "$3" > "$vm/packages.log" 2>&1 || { tail -30 "$vm/packages.log"; exit 1; }
guest 'sudo npm install --global @openai/codex@0.177.3 2>&1 | tail -2; echo "RESULT after the packages: $(fusermount3 --version), $(codex --version)"; new/codexfold setup status --json'

say "the install test, with the real Codex"
guest 'mkdir -p ~/work && export TMPDIR=~/work && cd repo && PATH=$HOME/go/bin:$PATH GOTOOLCHAIN=local ./scripts/test-install.sh ~/old/codexfold codex ~/new/codexfold'
echo "RESULT the install test passed"

say "the ordinary ~/.codex"
guest 'mkdir -p ~/.codex && printf "model = \"test\"\n" > ~/.codex/config.toml && cp ~/.codex/config.toml ~/config.before && python3 repo/bench/machine.py make && python3 repo/bench/machine.py same ordinary'
guest 'cd old && ./codexfold setup start --apply --codex-compression-off --install-argument=--enrollment-interval=2s --install-argument=--enrollment-stable-for=1s --install-argument=--enrollment-batch-size=16'
guest 'python3 repo/bench/machine.py folded && python3 repo/bench/machine.py same "turned on with $(~/.local/bin/codexfold --version)"'
guest 'python3 repo/bench/machine.py change'
say "restart"
restart; guest 'python3 repo/bench/machine.py same "restarted right after changes"'
say "update"
guest '~/.local/bin/codexfold fs service update-binary ~/new/codexfold --apply && python3 repo/bench/machine.py same "updated to $(~/.local/bin/codexfold --version)"'
guest 'python3 repo/bench/machine.py change'
restart; guest 'python3 repo/bench/machine.py same "restarted after the update"'
say "kill"
for _ in 1 2 3; do
  guest 'kill -KILL $(systemctl --user show -P MainPID com.codexfold.fs.service); python3 repo/bench/machine.py same "killed"'
done
for round in 1 2 3; do
  say "power cut $round"
  old=$(boot_id)
  guest 'python3 repo/bench/machine.py write '$round > "$vm/written.txt" 2>/dev/null & writer=$!
  sleep $((8 + round * 4))
  # The machine stops for good first, so nothing is confirmed after this.
  monitor stop; sleep 0.5
  last=$(grep -E '^[0-9]+$' "$vm/written.txt" | tail -1)
  monitor cont
  power_cut "$old"; kill $writer 2>/dev/null || true; wait $writer 2>/dev/null || true
  # Up to what was read before the machine stopped.
  guest "python3 repo/bench/machine.py written $last $round && python3 repo/bench/machine.py same 'power cut $round'"
  # The next round starts from ordinary content again.
  guest 'python3 repo/bench/machine.py folded' || true
done
if guest 'command -v getenforce >/dev/null'; then
  say "SELinux"
  guest 'echo "RESULT SELinux $(getenforce)"; ps -eZ | grep codexfold; ls -Zd ~/.local/bin/codexfold ~/.codex/fold-store ~/.codex/fold-fs; ls -Z ~/.codex/sessions/2026/01/00/ | head -2; restorecon -Rv ~/.codex ~/.local ~/.config 2>&1 | tail -5; python3 repo/bench/machine.py same "after restorecon"; echo "denials since the machine exists:"; sudo ausearch -m avc,user_avc,selinux_err -i 2>&1 | tail -60'
fi
say "turn off and remove, as docs/turn-off.md says"
guest 'set -e; c=~/.local/bin/codexfold; $c fs restore-all --apply | tail -12; $c fs service stop --apply; $c fs namespace deactivate --apply; python3 repo/bench/machine.py same "turned off"
  systemctl --user disable com.codexfold.fs.service; rm ~/.config/systemd/user/com.codexfold.fs.service; rm -r ~/.codex/fold-store ~/.codex/fold-native ~/.local/bin/codexfold
  cmp ~/config.before ~/.codex/config.toml; echo "left in ~/.codex:"; ls -A ~/.codex; find ~ -name "*codexfold*" -not -path "$HOME/repo/*" -not -path "$HOME/old/*" -not -path "$HOME/new/*" 2>/dev/null'
restart; guest 'python3 repo/bench/machine.py same "restarted after the removal"; systemctl --user list-units --all | grep -i codexfold || echo "RESULT nothing of CodexFold runs"; mount | grep -i fold || true'

say "kills while four programs write, ten minutes"
guest 'export TMPDIR=~/work PATH=$HOME/go/bin:$PATH GOTOOLCHAIN=local && cd repo && RUNNER_ENVIRONMENT=github-hosted GITHUB_ACTIONS=true PYTHONUTF8=1 python3 -u scripts/release-tests/pressure.py ~/new/codexfold' > "$vm/pressure.log" 2>&1 && echo "RESULT the release test passed" || { echo "RESULT the release test FAILED"; grep "minute\|Error" "$vm/pressure.log"; cut -c1-300 "$vm/pressure.log" | tail -60; }
tail -12 "$vm/pressure.log"

if guest 'command -v getenforce >/dev/null'; then
  guest 'command -v semanage >/dev/null || sudo dnf -yq install policycoreutils-python-utils >/dev/null 2>&1; true'
  for role in staff_u user_u; do
    say "a person whom SELinux confines: $role"
    guest "sudo useradd -m -Z $role p-$role && sudo mkdir -p ~p-$role/.ssh ~p-$role/new ~p-$role/repo && sudo cp .ssh/authorized_keys ~p-$role/.ssh/ && sudo cp new/codexfold ~p-$role/new/ && sudo cp -r repo/bench ~p-$role/repo/ && sudo chown -R p-$role: ~p-$role && sudo restorecon -R ~p-$role"
    as=p-$role guest 'id -Z; python3 repo/bench/machine.py make; new/codexfold setup start --apply --codex-compression-off --install-argument=--enrollment-interval=2s --install-argument=--enrollment-stable-for=1s --install-argument=--enrollment-batch-size=16; echo "exit $?"; python3 repo/bench/machine.py same "confined, turned on"; [ -L ~/.codex/sessions ] && python3 repo/bench/machine.py folded && kill -KILL $(systemctl --user show -P MainPID com.codexfold.fs.service); python3 repo/bench/machine.py same "confined, killed"; ps -eZ | grep codexfold' 2>&1 | sed "s/RESULT/RESULT $role/" || true
    guest "sudo ausearch -m avc,user_avc,selinux_err -i 2>&1 | grep -v '^----' | grep denied | tail -12 | cut -c1-400" || true
    say "$role again, with the labels that the policy names"
    as=p-$role guest 'restorecon -Rv ~/.config ~/.local 2>&1 | tail -6; new/codexfold setup start --apply --codex-compression-off --install-argument=--enrollment-interval=2s --install-argument=--enrollment-stable-for=1s --install-argument=--enrollment-batch-size=16; echo "exit $?"; python3 repo/bench/machine.py same "confined, labels set"; [ -L ~/.codex/sessions ] && python3 repo/bench/machine.py folded; systemctl --user status com.codexfold.fs.service 2>&1 | head -12; ps -eZ | grep codexfold; find ~/.config ~/.local -name "*codexfold*"' 2>&1 | sed "s/RESULT/RESULT $role/" || true
    guest "sudo ausearch -m avc,user_avc,selinux_err -ts recent -i 2>&1 | grep denied | tail -12 | cut -c1-400" || true
  done
fi
say "done"
