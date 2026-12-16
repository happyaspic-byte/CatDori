#!/usr/bin/env bash
# Keep one reporting job even when only documentation has changed.
set -euo pipefail
base=${BASE_SHA:-}
code=false
web=false
version=""
if [[ ! "$base" =~ ^[0-9a-f]{40}$ || "$base" == 0000000000000000000000000000000000000000 ]] ||
    ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  code=true
  web=true
else
  range="$base..HEAD"
  if [[ "${GITHUB_EVENT_NAME:-}" == pull_request ]]; then
    range="$base...HEAD"
  fi
  git diff --check "$range" >&2
  names=$(mktemp)
  trap 'rm -f -- "$names"' EXIT
  git diff --name-only --no-renames -z "$range" >"$names"
  while IFS= read -r -d '' file; do
    case "$file" in
      VERSION)
        code=true
        web=true
        if [[ "${GITHUB_EVENT_NAME:-}" == push && -f VERSION ]]; then
          version=$(cat VERSION)
          [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[0-9]+)?$ ]] || { echo 'Invalid VERSION' >&2; exit 1; }
        fi
        ;;
      web/*.go|internal/hub/*|tests/*|scripts/*|.github/workflows/*|Makefile)
        code=true
        web=true
        ;;
      web/*) web=true ;;
      docs/*|README*.md|PROGRESS.md|AGENTS.md|ARCHITECTURE.md|CHANGELOG.md|DECISIONS.md|HANDOFF.md|ROADMAP.md|*.toon) ;;
      *) code=true ;;
    esac
  done <"$names"
fi
printf 'code=%s\nweb=%s\n' "$code" "$web"
printf 'version=%s\n' "$version"
