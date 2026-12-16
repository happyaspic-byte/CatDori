#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
npm --prefix web ci --ignore-scripts --no-audit --no-fund
npm --prefix web run build
node scripts/build.mjs package "${1:-${VERSION:-dev}}"
