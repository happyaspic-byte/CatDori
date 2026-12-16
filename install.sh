#!/usr/bin/env bash
# Non-root binary installer for Ubuntu and macOS. Verify the script itself
# against the trusted source revision before executing it.
set -euo pipefail
umask 077

usage() {
  cat <<'HELP'
Usage: bash install.sh [options]
  --version vX.Y.Z        Pin a published CatDori version (default latest stable)
  --from-dir DIR          Install from local release files and SHA256SUMS
  --bin-dir DIR           Destination (default $HOME/.local/bin)
  --sha256 HEX            Also require a trusted CatDori binary digest
  --no-omp                Skip installing a missing OMP (e.g. remote-only hub)
  --systemd               Configure and start the systemd user service
  --auto-update           Also enable the opt-in weekly update timer
  --help                  Print help
An existing CatDori installation must be updated with catdori update.
HELP
}
fail() { printf 'catdori: %s\n' "$*" >&2; exit 1; }
download() {
  curl --proto '=https' --proto-redir '=https' --location --fail --silent --show-error \
    --retry 2 --connect-timeout 20 --max-time 600 "$1" --output "$2"
}
digest() {
  if command -v sha256sum >/dev/null; then
    sha256sum <"$1" | awk '{print $1}'
  else
    shasum -a 256 <"$1" | awk '{print $1}'
  fi
}
target_dir="$HOME/.local/bin"
version=latest
install_omp=1
source_dir=''
pin=''
service=''
while (($#)); do
  case $1 in
    --version) version=${2:?missing version}; shift ;;
    --from-dir) source_dir=${2:?missing directory}; shift ;;
    --bin-dir) target_dir=${2:?missing bin directory}; shift ;;
    --sha256) pin=${2:?missing digest}; shift ;;
    --no-omp) install_omp=0 ;;
    --systemd) [[ $service == --auto-update ]] || service=--systemd ;;
    --auto-update) service=--auto-update ;;
    --help|-h) usage; exit 0 ;;
    *) fail "unknown option: $1" ;;
  esac
  shift
done
[[ $target_dir == /* && $target_dir != / ]] || fail 'use a dedicated absolute bin directory'
[[ $version == latest || $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] || fail 'invalid release tag'
[[ -z $pin || $pin =~ ^[0-9a-f]{64}$ ]] || fail 'invalid SHA256 pin'
case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) fail 'use a Windows release executable on Windows' ;;
esac
case $(uname -m) in
  x86_64|amd64) arch=amd64; omp_arch=x64 ;;
  arm64|aarch64) arch=arm64; omp_arch=arm64 ;;
  *) fail 'supported architectures: amd64 and arm64' ;;
esac
if [[ -n $service ]]; then
  [[ $os == linux ]] || fail 'systemd requires Linux'
  systemctl --user show-environment >/dev/null || fail 'start a systemd user session first'
fi

mkdir -p "$target_dir"
dest="$target_dir/catdori"
for f in "$dest" "$dest.installed"; do
  [[ ! -e $f && ! -L $f ]] || fail "already installed at $dest, use catdori update"
done
work=$(mktemp -d "$target_dir/.catdori-install.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
name="catdori-$os-$arch"
if [[ -n $source_dir ]]; then
  cp "$source_dir/SHA256SUMS" "$work/sums"
  cp "$source_dir/$name" "$work/client"
else
  url="https://github.com/happyaspic-byte/CatDori/releases"
  if [[ $version == latest ]]; then url="$url/latest/download"; else url="$url/download/$version"; fi
  download "$url/SHA256SUMS" "$work/sums"
  download "$url/$name" "$work/client"
fi
expected=$(awk -v name="$name" '$2 == name {print $1}' "$work/sums")
[[ $expected =~ ^[0-9a-f]{64}$ && $(digest "$work/client") == "$expected" ]] || fail 'CatDori checksum mismatch'
[[ -z $pin || $expected == "$pin" ]] || fail 'CatDori digest differs from trusted pin'
chmod 755 "$work/client"
installed_version=$("$work/client" version)
[[ $version == latest || v$installed_version == "$version" ]] || fail 'CatDori version mismatch'

# OMP is downloaded directly from upstream. The checksum list is pinned to
# GitHub's digest for OMP v19.7.0, not re-derived from the downloaded binary.
if ((install_omp)) && ! command -v omp >/dev/null && [[ ! -x $target_dir/omp ]]; then
  base=https://github.com/can1357/oh-my-pi/releases/download/v19.7.0
  asset="omp-$os-$omp_arch"
  download "$base/SHA256SUMS.txt" "$work/omp-sums"
  [[ $(digest "$work/omp-sums") == 8067e3b50bceb43ecbaea5d349c6a475e33456b7a23ca2e49e6fee82655ccd5b ]] || fail 'unexpected OMP manifest'
  download "$base/$asset" "$work/omp"
  want=$(awk -v name="$asset" '$2 == name {print $1}' "$work/omp-sums")
  [[ $want =~ ^[0-9a-f]{64}$ && $(digest "$work/omp") == "$want" ]] || fail 'OMP checksum mismatch'
  chmod 755 "$work/omp"
  [[ $("$work/omp" --version) == omp/19.7.0 ]] || fail 'OMP version mismatch'
  ln "$work/omp" "$target_dir/omp"
fi
printf 'catdori-install-v1\n' > "$work/marker"
ln "$work/client" "$dest"
ln "$work/marker" "$dest.installed"
export PATH="$target_dir:$PATH"
printf 'CatDori %s installed at %s\n' "$installed_version" "$dest"
if [[ -n $service ]]; then
  "$dest" setup --yes "$service"
  "$dest" start
  "$dest" health
else
  printf 'Include %s in PATH, then run catdori setup, catdori start and catdori health.\n' "$target_dir"
fi
