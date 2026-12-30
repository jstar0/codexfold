#!/usr/bin/env bash
set -euo pipefail

# Follow the README on a real machine with a disposable Codex home: install,
# activate, fold, write, survive a crash, uninstall. Every step compares
# complete files. The steps are the same everywhere; what only one system can
# answer comes from scripts/test-install/<system>.sh.
#
# With a second argument, the real Codex works in the same home: it starts
# sessions, continues them after every step, and has to remember all of it. A
# local stand-in answers for the model, so this needs no account.
# On Linux a third argument updates the service after changing folded files.

codexfold=$(realpath "${1:?usage: test-install.sh /path/to/codexfold [codex] [new-codexfold]}")
codex=${2:-}
case "$(uname -s)" in
  Linux) system=linux ;;
  MINGW* | MSYS*) system=windows ;;
  *) echo "no install test for $(uname -s)" >&2; exit 1 ;;
esac

work=$(mktemp -d)
export CODEX_HOME="$work/codex"
expected="$work/expected"
mkdir -p "$CODEX_HOME"
if ! preview=$("$codexfold" fs service install --canonical-namespace 2>&1); then
  rm -rf "$work"
  # Runs by itself as soon as the platform has a service.
  if [[ "$preview" == *"on this system yet"* ]]; then
    printf '%s install: SKIPPED, not built yet\n' "$system"
    exit 0
  fi
  echo "$preview" >&2
  exit 1
fi

# shellcheck source=/dev/null
source "$(dirname "${BASH_SOURCE[0]}")/test-install/$system.sh"
refuse_existing_service
# The release before the first Windows setup predates "setup start".
# Start that Linux upgrade with compression already off, as beta.2 required.
compression=true
if [[ "$system" == linux && -n "${3:-}" && $("$codexfold" --version) == "codexfold version 0.6.0-beta.2" ]]; then
  compression=false
fi
finish() {
  status=$?
  if [[ $status -ne 0 ]]; then
    show_service || true
    tail -n 60 "$CODEX_HOME/fold-store/service/logs/"*.log "$work/codex.log" 2>/dev/null || true
  fi
  [[ -z "${model_pid:-}" ]] || kill "$model_pid" 2>/dev/null || true
  remove_service || true
  chmod -R u+w "$work" 2>/dev/null || true
  # Windows keeps a folder as long as a program uses it. After 10 seconds the
  # programs that run are listed, to find the one that does.
  for try in $(seq 1 120); do
    if rm -rf "$work" 2>/dev/null; then exit "$status"; fi
    [[ $try -ne 20 ]] || show_programs || true
    sleep 0.5
  done
  rm -rf "$work"
  exit "$status"
}
trap finish EXIT

step() { printf '\n== %s\n' "$*"; }
same() {
  diff -r "$expected/sessions" "$CODEX_HOME/sessions/"
  diff -r "$expected/archived_sessions" "$CODEX_HOME/archived_sessions/"
}
folded() { find "$CODEX_HOME/fold-store/fs/sessions" -name state.json 2>/dev/null | wc -l; }
wait_for() {
  local what=$1; shift
  for _ in $(seq 1 120); do
    if "$@"; then return 0; fi
    sleep 0.5
  done
  echo "timed out waiting for: $what" >&2
  return 1
}

if [[ -n "$codex" ]]; then
  mkdir "$work/project"
  go build -o "$work/model.exe" "$(dirname "${BASH_SOURCE[0]}")/test-install/model.go"
  "$work/model.exe" "$work/address" "$work/requests" &
  model_pid=$!
  wait_for "the stand-in for the model" test -s "$work/address"
  cat > "$CODEX_HOME/config.toml" <<EOF
model = "test"
model_provider = "local"
check_for_update_on_startup = false
[analytics]
enabled = false
[features]
local_thread_store_compression = $compression
[model_providers.local]
name = "local"
base_url = "http://$(cat "$work/address")/v1"
wire_api = "responses"
EOF
  cp "$CODEX_HOME/config.toml" "$work/config.toml"
fi
# compresses STATE asks the real Codex whether it compresses sessions itself.
compresses() {
  [[ -n "$codex" ]] || return 0
  [[ $("$codex" features list | awk '$1 == "local_thread_store_compression" { print $NF }') == "$1" ]]
}
session='' rollout='' said=()
# codex_says TEXT continues the current session, or starts one if session is empty.
codex_says() {
  [[ -n "$codex" ]] || return 0
  local resume=() text before
  if [[ -n "$session" ]]; then resume=(resume "$session"); else said=(); fi
  (cd "$work/project" && timeout 60 "$codex" exec "${resume[@]}" --skip-git-repo-check "$1") </dev/null >"$work/codex.log" 2>&1
  said+=("$1")
  for text in "${said[@]}"; do
    grep -qF -- "$text" <<< "$(tail -n 1 "$work/requests")" || { echo "Codex forgot: $text" >&2; return 1; }
  done
  if [[ -z "$session" ]]; then
    rollout=$(cd "$CODEX_HOME" && find sessions/ -type f -name 'rollout-*.jsonl' | while read -r file; do
      [[ -e "$expected/$file" ]] || echo "$file"
    done)
    [[ -f "$CODEX_HOME/$rollout" ]] || { echo "not exactly one new session: $rollout" >&2; return 1; }
    session=${rollout%.jsonl}
    session=${session: -36}
    mkdir -p "$(dirname "$expected/$rollout")"
  else
    # Codex only appends, so everything before this turn has to be unchanged.
    before=$(wc -c < "$expected/$rollout")
    [[ $(wc -c < "$CODEX_HOME/$rollout") -gt $before ]] || { echo "Codex wrote nothing" >&2; return 1; }
    cmp -n "$before" "$expected/$rollout" "$CODEX_HOME/$rollout"
  fi
  cp "$CODEX_HOME/$rollout" "$expected/$rollout"
  printf 'Codex remembers %d messages\n' "${#said[@]}"
}

step "create sessions Codex would write, plus one in a format nobody has seen"
day="sessions/2026/01/02"
mkdir -p "$CODEX_HOME/$day" "$CODEX_HOME/archived_sessions"
for name in one two; do
  for i in $(seq 1 4000); do
    printf '{"type":"response_item","ordinal":%d,"text":"the same long output appears in every session, line %d"}\n' "$i" "$i"
  done > "$CODEX_HOME/$day/rollout-$name.jsonl"
  printf '{"only":"%s"}\n' "$name" >> "$CODEX_HOME/$day/rollout-$name.jsonl"
done
head -c 700000 /dev/urandom > "$CODEX_HOME/archived_sessions/future-format.v9"
mkdir "$expected"
cp -a "$CODEX_HOME/sessions" "$CODEX_HOME/archived_sessions" "$expected/"
touch -d '2 hours ago' "$CODEX_HOME/$day/"* "$CODEX_HOME/archived_sessions/"*
codex_says "said before CodexFold was installed"
compresses "$compression"

step "set up"
if [[ "$compression" == false ]]; then
  program="$work/codexfold"
  cp "$codexfold" "$program"
  "$program" fs service install --apply --canonical-namespace \
    --enrollment-interval 2s --enrollment-stable-for 1s --enrollment-batch-size 4
  "$program" fs namespace activate --apply
else
  "$codexfold" setup start --apply --codex-compression-off --install-argument=--enrollment-interval=2s \
    --install-argument=--enrollment-stable-for=1s --install-argument=--enrollment-batch-size=4
fi
[[ -L "$CODEX_HOME/sessions" ]]
same
compresses false
codex_says "said through the mount"

step "wait for every file to fold"
all_folded() { [[ $(folded) -eq $(find "$expected" -type f | wc -l) ]]; }
wait_for "every file to fold" all_folded
same
mkdir "$work/copy"
cp -a "$CODEX_HOME/sessions/" "$work/copy/sessions"
cp -aL "$CODEX_HOME/archived_sessions" "$work/copy/archived_sessions"
diff -r "$expected" "$work/copy"
codex_says "said in a folded session"

step "read the numbers an interface shows"
numbers="$CODEX_HOME/fold-store/fs/status/storage.json"
number() { sed -n "s/.*\"$1\": *\([0-9][0-9]*\).*/\1/p" "$numbers"; }
has_numbers() { [[ -s "$numbers" && -n $(number logical_bytes) && -n $(number physical_bytes) ]]; }
wait_for "the sizes in $numbers" has_numbers
[[ -s "$CODEX_HOME/fold-store/fs/status/managed.json" ]]

step "append, overwrite and truncate folded files"
one="$day/rollout-one.jsonl"
two="$day/rollout-two.jsonl"
for root in "$expected" "$CODEX_HOME"; do
  printf '{"appended":true}\n' >> "$root/$one"
  printf 'XYZ' | dd of="$root/$two" bs=1 seek=16384 conv=notrunc status=none
  truncate -s 300000 "$root/archived_sessions/future-format.v9"
done
sync
same

if [[ -n "${3:-}" ]]; then
  candidate=$(realpath "$3")
  step "update from $("$codexfold" --version) to $("$candidate" --version)"
  cmp "$program" "$codexfold"
  if cmp -s "$program" "$candidate"; then
    echo "the old and new programs are identical" >&2
    exit 1
  fi
  "$program" fs service update-binary "$candidate" --apply
  cmp "$program" "$candidate"
  codexfold=$candidate
  is_mounted "$CODEX_HOME/fold-fs"
  same
fi

step "kill the service and let the system bring it back"
old=$(service_pid)
kill_process "$old"
restarted() {
  local now
  now=$(service_pid)
  [[ "$now" != 0 && "$now" != "$old" ]] && is_mounted "$CODEX_HOME/fold-fs" && [[ -r "$CODEX_HOME/$one" ]]
}
wait_for "the service to restart" restarted
same
codex_says "said after the crash"
session=''
codex_says "a new session on the mount"
codex_says "and continued"
same

step "uninstall"
"$codexfold" fs restore-all --apply
"$codexfold" fs service stop --apply
"$codexfold" fs namespace deactivate --apply
[[ -d "$CODEX_HOME/sessions" && ! -L "$CODEX_HOME/sessions" ]]
same
[[ -z "$codex" ]] || cmp "$work/config.toml" "$CODEX_HOME/config.toml"
compresses "$compression"
codex_says "said after CodexFold was removed"
# Codex may have saved paths inside the mount; they have to stay readable.
cmp "$expected/$one" "$CODEX_HOME/fold-fs/$one"

printf '\n%s install: PASS\n' "$system"
