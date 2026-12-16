#!/usr/bin/env bash
# Exercise the offline installer, service, upgrade and rollback in private paths.
# Operates only on CI-built executables with ephemeral homes and credentials.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
bin="$tmp/bin"
export CATDORI_HOME="$tmp/private hub"
trap 'if [[ -x "$bin/catdori" ]]; then "$bin/catdori" stop >/dev/null || :; fi; rm -rf -- "$tmp"' EXIT
name="catdori-$(go env GOHOSTOS)-$(go env GOHOSTARCH)"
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
addr=$(node -e 'const s=require("net").createServer(); s.listen(0,"127.0.0.1",()=>{console.log("127.0.0.1:"+s.address().port);s.close()})')
client() { "$bin/catdori" "$@"; }
test "$(client version)" = 0.1.0-smoke
client setup --listen "$addr" --yes
client start
client health
client update --json --file "$bin/catdori" --sha256 "$(hash "$bin/catdori")" | grep -F '"changed":false'
if client update --file "$tmp/new" --sha256 "$(hash "$tmp/new")"; then
  echo 'replaced a running service without --restart'
  exit 1
fi
client health --json | grep -F '0.1.0-smoke'
client backup "$tmp/backup.zip"
client update --restart --file "$tmp/new" --sha256 "$(hash "$tmp/new")"
test "$(client version)" = 0.2.0-smoke
client health --json | grep -F '0.2.0-smoke'
client rollback --restart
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
