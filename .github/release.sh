#!/usr/bin/env bash
# Releases the given commit of main: a tag, the Homebrew formula, a GitHub release.
# Every step looks first at what is there, so a failed run can be started again.
set -euo pipefail

commit=$(git rev-parse "${1:?the commit to release}^{commit}")
formula=Formula/fabrk.rb

latest() { git tag --list 'v*' --sort=-version:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | sed -n 1p; }

# next goes to the next minor version, or to the next patch when every new commit on main has [patch].
next() {
  local last=$1 major minor patch sha
  IFS=. read -r major minor patch <<<"${last#v}"
  for sha in $2; do
    if ! git log -1 --format=%B "$sha" | grep -qF '[patch]'; then
      echo "v$major.$((minor + 1)).0"
      return
    fi
  done
  echo "v$major.$minor.$((patch + 1))"
}

git fetch --quiet --tags origin
last=$(latest)
# The formula of the last release is no reason for a new one.
commits=$(git rev-list --first-parent "$last..$commit" -- . ":(exclude)$formula")
if [[ -n $commits ]]; then
  tag=$(next "$last" "$commits")
  git tag -a "$tag" -m "$tag" "$commit"
  git push origin "refs/tags/$tag"
fi

# From here on it is about the newest tag, also when an earlier run made it.
tag=$(latest)
revision=$(git rev-parse "$tag^{commit}")
for try in 1 2 3 4 5; do
  git fetch --quiet origin main
  git checkout --quiet -B main origin/main
  sed -i -E "s|^( +tag: +)\"[^\"]*\"|\1\"$tag\"|; s|^( +revision: +)\"[^\"]*\"|\1\"$revision\"|" "$formula"
  git diff --quiet && break
  git commit --quiet -m "build: Homebrew formula for $tag" "$formula"
  git push origin main && break
  [[ $try -lt 5 ]] || exit 1 # somebody else pushed each time
done

# The last step, because fabrk tells people about a release as soon as it is there.
if ! gh release view "$tag" >/dev/null 2>&1; then
  gh release create "$tag" --verify-tag --latest --generate-notes
fi
echo "released $tag"
