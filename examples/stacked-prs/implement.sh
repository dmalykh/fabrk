#!/bin/bash
# Implements the issue in FABRK_ITEM on top of its base, and opens the PR.
set -euo pipefail
item() { jq -r ".$1" <<<"$FABRK_ITEM"; }
number="$(item number)" url="$(item url)" branch="$(item branch)" base="$(item base)"
repo="$(cut -d/ -f4,5 <<<"$url")"

git fetch --quiet --prune origin
at="$(git rev-parse "origin/$base")"
expected="$(git rev-parse --quiet --verify "origin/$branch" || true)" # of a run before that ended too early

# A directory of its own, so several issues can be built at once. Nothing is left when a run fails.
work="$(mktemp -d)"
trap 'git worktree remove --force "$work/tree"; rm -rf "$work"' EXIT
git worktree add --quiet --detach "$work/tree" "$at"

# Give the agent the tools that your repo needs, for example to run the tests.
(cd "$work/tree" && claude -p "Implement the issue $url in this directory, and commit the result. Do not push, and do not open a PR." \
  --permission-mode acceptEdits --allowedTools "Bash(gh issue view *)" "Bash(git add *)" "Bash(git commit *)")

if [ "$(git -C "$work/tree" rev-parse HEAD)" = "$at" ]; then
  echo "the agent made no commit" >&2
  exit 1
fi
git -C "$work/tree" push --quiet --force-with-lease="$branch:$expected" origin "HEAD:refs/heads/$branch"
printf 'Closes #%s\n\n<!-- stack: %s %s -->\n' "$number" "$base" "$at" |
  gh api "repos/$repo/pulls" -f title="$(item title)" -f head="$branch" -f base="$base" -F body=@- --jq .html_url
