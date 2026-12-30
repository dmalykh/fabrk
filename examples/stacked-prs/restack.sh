#!/bin/bash
# Moves the commits of one PR to the place where it belongs now, and tells GitHub about it.
set -euo pipefail
item() { jq -r ".$1" <<<"$FABRK_ITEM"; }
pr="$(item pr)" branch="$(item branch)" base="$(item base)" old="$(item stands_at)"
repo="$(cut -d/ -f4,5 <<<"$(item url)")"

git fetch --quiet --prune origin
at="$(git rev-parse "origin/$base")"
expected="$(git rev-parse "origin/$branch")"

work="$(mktemp -d)"
root="$PWD"
trap 'cd "$root"; git worktree remove --force "$work/tree"; rm -rf "$work"' EXIT
git worktree add --quiet --detach "$work/tree" "$expected"
cd "$work/tree"

export GIT_EDITOR=true # nobody writes messages here

# When the PR does not stand on the old commit any more, a run before or a person moved it already.
if git merge-base --is-ancestor "$old" HEAD && ! git rebase --quiet --onto "$at" "$old"; then
  claude -p "A rebase stopped with conflicts in this directory. Solve them so that both changes stay, and end the rebase with: git rebase --continue" \
    --permission-mode acceptEdits --allowedTools "Bash(git add *)" "Bash(git rebase --continue)"
  if [ -d "$(git rev-parse --git-path rebase-merge)" ]; then
    echo "the conflicts are not solved" >&2
    exit 1
  fi
fi

git push --quiet --force-with-lease="$branch:$expected" origin "HEAD:refs/heads/$branch"
if [ "$(item pr_base)" != "$base" ]; then
  gh api -X PATCH "repos/$repo/pulls/$pr" -f base="$base" --silent
fi
# The last step: when something before it fails, the next run does all of it again.
gh api "repos/$repo/pulls/$pr" --jq .body |
  sed -E "s|<!-- stack: .* -->|<!-- stack: $base $at -->|" |
  gh api -X PATCH "repos/$repo/pulls/$pr" -F body=@- --silent
