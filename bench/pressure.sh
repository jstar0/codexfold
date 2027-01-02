#!/usr/bin/env bash
# pressure.sh IMAGE SHA256 INSTALL-COMMAND: only the ten minutes with kills
source "$(dirname "${BASH_SOURCE[0]}")/vm.sh"
create "$1" "$2"
git archive HEAD scripts bench cmd internal go.mod go.sum | guest 'mkdir -p repo new work && tar -x -C repo'
scp -q -i "$vm/key" -P 2222 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null new/* person@127.0.0.1:new/
tar -C "$(go env GOROOT)" -cz . | guest 'mkdir go && tar -xz -C go'
guest "$3" > "$vm/packages.log" 2>&1 || { tail -30 "$vm/packages.log"; exit 1; }
guest '. /etc/os-release; echo "RESULT $PRETTY_NAME, home on $(stat -f -c %T ~), SELinux $(getenforce 2>/dev/null || echo none)"'
result=passed
guest 'export TMPDIR=~/work PATH=$HOME/go/bin:$PATH GOTOOLCHAIN=local && cd repo && RUNNER_ENVIRONMENT=github-hosted GITHUB_ACTIONS=true PYTHONUTF8=1 python3 -u scripts/release-tests/pressure.py ~/new/codexfold' > "$vm/pressure.log" 2>&1 || result=FAILED
echo "RESULT the release test $result"
echo "RESULT refused because of an attribute: $(grep -c 'unproved extended attributes' "$vm/pressure.log") lines"
grep -v '^20..-..-..T\|^load file' "$vm/pressure.log" | cut -c1-300 | tail -80
