#!/usr/bin/env bash
# Exercise the offline installer, service, upgrade and rollback in private paths.
# Operates only on CI-built executables with ephemeral homes and credentials.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
bin="$tmp/bin"
export CATDORI_HOME="$tmp/private hub"
other="$tmp/second hub"
name="catdori-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
cleanup() {
  for home in "$CATDORI_HOME" "$other"; do
    if [[ -x "$tmp/$name" && -f "$home/control.json" ]]; then
      "$tmp/$name" --home "$home" stop >/dev/null || :
    fi
  done
  rm -rf -- "$tmp"
}
trap cleanup EXIT
go build -trimpath -o "$tmp/$name" -ldflags "-X github.com/happyaspic-byte/CatDori/internal/instance.Version=0.1.0-smoke" ./cmd/catdori
go build -trimpath -o "$tmp/new" -ldflags "-X github.com/happyaspic-byte/CatDori/internal/instance.Version=0.2.0-smoke" ./cmd/catdori
hash() {
  if command -v sha256sum >/dev/null; then sha256sum < "$1" | awk '{print $1}'; else shasum -a 256 < "$1" | awk '{print $1}'; fi
}
install_local() {
  ./install.sh --from-dir "$tmp" --no-omp --bin-dir "$bin"
}
printf '%064d  %s\n' 0 "$name" > "$tmp/SHA256SUMS"
if install_local; then echo 'accepted incorrect checksum'; exit 1; fi
test ! -e "$bin/catdori"
printf '%s  %s\n' "$(hash "$tmp/$name")" "$name" > "$tmp/SHA256SUMS"
install_local
if install_local; then echo 'overwrote existing installation'; exit 1; fi
export HOME="$tmp"
export XDG_CONFIG_HOME="$tmp/.config"
address() {
  node -e 'const s=require("net").createServer(); s.listen(0,"127.0.0.1",()=>{console.log("127.0.0.1:"+s.address().port);s.close()})'
}
client() { "$bin/catdori" "$@"; }
second() { client --home "$other" "$@"; }
reject_shared_change() {
  local before version
  before=$(second health --json)
  version=$(client version)
  if client --json "$@" >"$tmp/out" 2>"$tmp/err"; then
    echo "changed an installation used by another hub: $1"
    exit 1
  fi
  test ! -s "$tmp/out"
  grep -F 'another hub' "$tmp/err"
  test -s "$bin/catdori.installed"
  test "$(client version)" = "$version"
  test "$(second health --json)" = "$before"
}
test "$(client version)" = 0.1.0-smoke
if client uninstall; then echo 'uninstalled without confirmation'; exit 1; fi
client uninstall --yes
test ! -e "$bin/catdori"
test ! -e "$bin/catdori.installed"
test ! -e "$CATDORI_HOME"
install_local
second setup --listen "$(address)" --omp "$tmp/no-local-omp" --yes
second start
reject_shared_change uninstall --yes
test ! -e "$CATDORI_HOME"
client setup --listen "$(address)" --omp "$tmp/no-local-omp" --yes
reject_shared_change uninstall --yes
reject_shared_change update --file "$tmp/new" --sha256 "$(hash "$tmp/new")"
reject_shared_change update --restart --file "$tmp/new" --sha256 "$(hash "$tmp/new")"
if client health; then echo 'started a previously stopped hub on failure'; exit 1; fi
client start
started=$(client health --json)
client update --restart --json --file "$bin/catdori" --sha256 "$(hash "$bin/catdori")" | grep -F '"changed":false'
test "$(client health --json)" = "$started"
reject_shared_change uninstall --yes
client health
reject_shared_change update --restart --file "$tmp/new" --sha256 "$(hash "$tmp/new")"
client health
second stop
if client project add accidental-local "$tmp/projects" --remote-only; then
  echo 'registered a local directory despite --remote-only'
  exit 1
fi
client project add remote team/app --remote-only --json | grep -F '"path":"team/app"'
reject_rollback() {
  local before
  before=$(client health --json)
  if client rollback --restart --json >"$tmp/out" 2>"$tmp/err"; then
    echo 'rolled back without a valid recovery record'
    exit 1
  fi
  grep -F "$1" "$tmp/err"
  test ! -s "$tmp/out"
  test "$(client health --json)" = "$before"
}
reject_rollback 'no rollback available'
client update --json --file "$bin/catdori" --sha256 "$(hash "$bin/catdori")" | grep -F '"changed":false'
if client update --file "$tmp/new" --sha256 "$(hash "$tmp/new")"; then
  echo 'replaced a running service without --restart'
  exit 1
fi
client health --json | grep -F '0.1.0-smoke'
client backup "$tmp/backup.zip"
check_change() {
  node -e '
    const result = JSON.parse(require("fs").readFileSync(0, "utf8"));
    if (result.action !== process.argv[1] || result.changed !== true ||
        result.status !== "ok" || result.version !== process.argv[2]) process.exit(1);
  ' "$@"
}
client update --json --restart --file "$tmp/new" --sha256 "$(hash "$tmp/new")" | check_change update 0.2.0-smoke
test "$(client version)" = 0.2.0-smoke
client health --json | grep -F '0.2.0-smoke'
second start
reject_shared_change rollback --restart
client health --json | grep -F '0.2.0-smoke'
client stop
reject_shared_change rollback
client start
second stop
record="$bin/.catdori.updates/$(hash "$bin/catdori").rollback"
cp "$record" "$tmp/valid.rollback"
printf 'interrupted' > "$record"
reject_rollback 'invalid rollback record'
cp "$tmp/valid.rollback" "$record"
client rollback --json --restart | check_change rollback 0.1.0-smoke
test "$(client version)" = 0.1.0-smoke
client health --json | grep -F '0.1.0-smoke'
client stop
client restore "$tmp/backup.zip" --yes
client start
client health --json | grep -F restore_review
client stop
client restore --activate --yes
client uninstall --yes
test ! -e "$bin/catdori"
test -s "$CATDORI_HOME/hub.db"
test -s "$CATDORI_HOME/config.json"
test -s "$CATDORI_HOME/admin.token"

# Capture the units generated by the actual installer and CLI. Fail the
# systemd reload deliberately so no real service or updater can be started.
if [[ $(go env GOHOSTOS) == linux ]]; then
  cat >"$bin/systemctl" <<'SYSTEMCTL'
#!/bin/sh
set -eu
case "$2" in
  show-environment) exit 0 ;;
  show) printf 'LoadState=not-found\nFragmentPath=\n'; exit 4 ;;
  daemon-reload)
    timer="$XDG_CONFIG_HOME/systemd/user/catdori-update.timer"
    if [ -s "$timer" ]; then cp "$timer" "$HOME/generated.timer"; else exit 0; fi
    exit 42 ;;
  *) exit 1 ;;
esac
SYSTEMCTL
  chmod 700 "$bin/systemctl"
  test_timer() (
    export HOME="$tmp/$1" PATH="$bin:$PATH"
    export CATDORI_HOME="$HOME/.catdori" XDG_CONFIG_HOME="$HOME/.config"
    if ./install.sh --from-dir "$tmp" --no-omp --bin-dir "$HOME/bin" "$@"; then
      echo 'ignored the failed systemd reload'
      exit 1
    fi
    grep -Fx 'OnCalendar=weekly' "$HOME/generated.timer"
    test ! -e "$XDG_CONFIG_HOME/systemd/user/catdori-update.timer"
  )
  test_timer --auto-update --systemd
  test_timer --systemd --auto-update
fi
