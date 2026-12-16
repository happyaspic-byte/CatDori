#!/usr/bin/env bash
# Release verification on non-root Linux with local sshd and loopback fixtures.
set -euo pipefail
cd "$(dirname "$0")/.."
test "$(uname -s)" = Linux
test "$(id -u)" != 0
test -x /usr/sbin/sshd || command -v sshd >/dev/null
export CATDORI_BINARY="${CATDORI_BINARY:-$PWD/dist/catdori-linux-amd64}"
test -x "$CATDORI_BINARY"

tools=$(mktemp -d)
trap 'rm -rf -- "$tools"' EXIT
cp scripts/omp-tests/package{,-lock}.json "$tools/"
npm --prefix "$tools" ci --ignore-scripts --no-audit --no-fund
# Use the platform binary from the integrity-checked npm lock directly.
case "$(uname -m)" in
  x86_64) arch=x64 ;;
  aarch64) arch=aarch64 ;;
  *) echo "Unsupported Linux architecture" >&2; exit 1 ;;
esac
bin="$tools/node_modules/@oven/bun-linux-$arch/bin"
export PATH="$bin:$tools/node_modules/.bin:$PATH"
test "$("$bin/bun" --version)" = 1.4.5
test "$("$tools/node_modules/.bin/omp" --version)" = omp/19.7.0

# Verified against the published asset metadata recorded in docs/analysis/superkit.md.
archive="$tools/superkit.zip"
if [[ -n "${SUPERKIT_ARCHIVE:-}" ]]; then
  cp "$SUPERKIT_ARCHIVE" "$archive"
else
  curl --proto '=https' --proto-redir '=https' --location --fail --retry 2 --max-time 120 \
    https://github.com/dbc-hbin/omp-superkit/releases/download/v0.7.6/omp-superkit-0.7.6.zip \
    --output "$archive"
fi
printf '%s  %s\n' 11ac46682b0c7b1f3f949a35c5160072e976493b091aebabd6d80b2bac102d1a "$archive" | sha256sum --check
unzip -q "$archive" -d "$tools"
export CATDORI_OMP_TEST=1 CATDORI_SSH_TEST=1 CATDORI_OMP_TEST_SUPERKIT="$tools/omp-superkit"
# This bounds the whole package, including dozens of cold OMP starts.
# Each test retains its own deadline for the worker or RPC operation.
go test -mod=readonly -count=1 -p 1 -timeout=25m -v ./internal/omp/... ./internal/worker/... ./tests/e2e/...
