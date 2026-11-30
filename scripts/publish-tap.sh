#!/usr/bin/env bash
# Publish the release's Homebrew definitions back to the source monorepo.
#
# Updates the owned root Homebrew definitions while preserving application code,
# documentation, and unrelated formulas. WASYNC_TAP_REMOTE can override the
# monorepo remote (including a local bare repository in tests). Authenticate Git
# with `gh auth setup-git` before calling this in CI. No separate tap key needed.
set -euo pipefail
asset_directory="${1:?Usage: scripts/publish-tap.sh ASSET_DIRECTORY}"
asset_directory="$(cd "$asset_directory" && pwd)"
project_dir="$(cd "$(dirname "$0")/.." && pwd)"
tap_remote="${WASYNC_TAP_REMOTE:-https://github.com/${GITHUB_REPOSITORY:-gehariharan/wasync}.git}"
tap_branch="${WASYNC_TAP_BRANCH:-main}"
max_attempts=3

tap_ssh_dir="$(mktemp -d)"
trap 'rm -rf "$tap_ssh_dir"' EXIT

cask_version() {
  # Prints the version "..." value of a cask read from stdin.
  sed -n 's/^[[:space:]]*version[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1
}

new_version="$(cask_version < "$asset_directory/wasync.rb")"
if [[ -z "$new_version" ]]; then
  echo "publish-tap: cannot read version from $asset_directory/wasync.rb" >&2
  exit 1
fi
if [[ ! "$new_version" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[A-Za-z0-9][A-Za-z0-9.-]*)?$ ]]; then
  echo "publish-tap: invalid version in $asset_directory/wasync.rb: $new_version" >&2
  exit 1
fi

# Stale-write protection using Semantic Versioning 2.0.0 ordering:
# a final version such as 0.1.0 or 1.0.0 sorts after every 0.1.0-preview.*,
# and numeric pre-release identifiers compare as numbers (so
# 0.1.0-preview.20261019000000 sorts after 0.1.0-preview.20261018060349 and
# after 0.1.0-preview.5). Returns 0 when $1 is strictly newer than $2.
version_is_newer() {
  python3 - "$1" "$2" <<'PY'
import re, sys

def parse(v):
    m = re.fullmatch(r'(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([A-Za-z0-9][A-Za-z0-9.-]*))?', v)
    if not m:
        raise ValueError(f"invalid version: {v!r}")
    core = tuple(int(x) for x in m.groups()[:3])
    pre = m.group(4)
    if pre is None:
        return (core, 1, ())
    parts = pre.split('.')
    if any(p == '' for p in parts):
        raise ValueError(f"invalid version: {v!r}")
    return (core, 0, tuple((0, int(p)) if p.isdigit() else (1, p) for p in parts))

sys.exit(0 if parse(sys.argv[1]) > parse(sys.argv[2]) else 1)
PY
}

# Returns 0 when the tap already holds a strictly newer wasync version, or a
# final release that a pre-release must not replace.
tap_has_newer() {
  local current
  current="$(git show "origin/$tap_branch:Casks/wasync.rb" 2>/dev/null | cask_version || true)"
  [[ -n "$current" && "$current" != "$new_version" ]] || return 1
  if [[ "$current" != *-* && "$new_version" == *-* ]]; then
    echo "publish-tap: tap already has the final release wasync $current; not publishing pre-release $new_version." >&2
    return 0
  fi
  version_is_newer "$current" "$new_version" || return 1
  echo "publish-tap: tap already has wasync $current, newer than $new_version; not publishing." >&2
  return 0
}

# Writes wasync-owned files into the working tree and stages them. Returns 0
# when a commit was created, 1 when there is nothing to change.
apply_and_commit() {
  mkdir -p Casks Formula
  cp "$asset_directory/watsagent.rb" Casks/watsagent.rb
  cp "$asset_directory/wasync.rb" Casks/wasync.rb
  cp "$asset_directory/watsagent-formula.rb" Formula/watsagent.rb
  cp "$asset_directory/watsagent-axi.rb" Formula/watsagent-axi.rb
  cp "$asset_directory/wasync-formula.rb" Formula/wasync.rb
  cp "$asset_directory/wasync-axi.rb" Formula/wasync-axi.rb
  cp "$asset_directory/whatsapp-axi.rb" Formula/whatsapp-axi.rb
  # lib/ is canonical source on main. An older release checkout must not
  # overwrite a helper fix merged while its signing job was in flight.
  local paths=(Casks/watsagent.rb Casks/wasync.rb Formula/watsagent.rb Formula/watsagent-axi.rb
    Formula/wasync.rb Formula/wasync-axi.rb Formula/whatsapp-axi.rb)
  if [[ ! -e README.md ]]; then
    cp "$project_dir/packaging/homebrew/README.md" README.md
    paths+=(README.md)
  fi
  if [[ ! -e LICENSE ]]; then
    cp "$project_dir/LICENSE" LICENSE
    paths+=(LICENSE)
  fi
  git add -- "${paths[@]}"
  if git diff --cached --quiet; then
    return 1
  fi
  git commit -q -m "Update prebuilt wasync release $new_version"
}

git clone -q --branch "$tap_branch" "$tap_remote" "$tap_ssh_dir/tap"
cd "$tap_ssh_dir/tap"
git config user.name 'wasync release automation'
git config user.email '41898282+github-actions[bot]@users.noreply.github.com'

if tap_has_newer; then exit 0; fi
if ! apply_and_commit; then
  echo "publish-tap: tap already up to date for wasync $new_version."
  exit 0
fi

for (( attempt = 1; attempt <= max_attempts; attempt++ )); do
  if git push -q origin "HEAD:$tap_branch"; then
    echo "publish-tap: published wasync $new_version (attempt $attempt)."
    exit 0
  fi
  if (( attempt == max_attempts )); then break; fi
  echo "publish-tap: push rejected (attempt $attempt of $max_attempts); rebasing on $tap_branch." >&2
  if ! git pull -q --rebase origin "$tap_branch"; then
    # A concurrent wasync publish touched the same files: rebuild on top of it.
    git rebase --abort 2>/dev/null || true
    git fetch -q origin "$tap_branch"
    git reset -q --hard "origin/$tap_branch"
    if tap_has_newer; then exit 0; fi
    if ! apply_and_commit; then
      echo "publish-tap: tap already up to date for wasync $new_version."
      exit 0
    fi
    continue
  fi
  if tap_has_newer; then exit 0; fi
done
echo "publish-tap: failed to push to the tap after $max_attempts attempts." >&2
exit 1
