#!/bin/bash
# Install Lever's versioned Git privacy hooks into this repository's .git/hooks directory.
# Uses --git-common-dir (never --git-path hooks, which follows global core.hooksPath) so
# symlinks land strictly inside this repo's .git/hooks and chain cleanly with any global hook.
set -euo pipefail

root="$(git rev-parse --show-toplevel)"
git_common_dir="$(git -C "$root" rev-parse --path-format=absolute --git-common-dir)"
hooks_dir="$git_common_dir/hooks"
mkdir -p "$hooks_dir"

for name in pre-commit commit-msg pre-push; do
  src="$root/scripts/hooks/$name"
  dst="$hooks_dir/$name"
  chmod +x "$src"
  ln -sfn "$src" "$dst"
  echo "installed $dst -> $src"
done
