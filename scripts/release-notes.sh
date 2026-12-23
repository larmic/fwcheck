#!/bin/sh
# Writes the notes of a GitHub release to stdout: the subjects of the commits since the previous
# version. Used by the release job of CI, which needs the full history (fetch-depth: 0).
# GitHub's generated notes list merged pull requests, and fwcheck commits to main directly.
#
# Usage: scripts/release-notes.sh <tag>
#   release      vX.Y.Z      since the previous release, so it includes what its candidates had
#   pre-release  vX.Y.Z-rc.N since the previous tag of any kind
set -eu

tag=${1:-}
[ -n "$tag" ] || { echo "usage: $0 <tag>" >&2; exit 2; }
git rev-parse -q --verify "refs/tags/$tag" >/dev/null || { echo "release-notes: no tag $tag" >&2; exit 1; }

case "$tag" in
  *-*) pattern='^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' ;;
  *) pattern='^v[0-9]+\.[0-9]+\.[0-9]+$' ;;
esac

# the newest matching tag below $tag, by version
previous=$(git tag --list 'v[0-9]*' --sort=-v:refname | grep -E "$pattern" |
  awk -v tag="$tag" 'found { print; exit } $0 == tag { found = 1 }')

range=$tag
[ -z "$previous" ] || range="$previous..$tag"

echo "## Changes"
echo
git log --no-merges --format='* %s (%h)' "$range"
if [ -n "$previous" ]; then
  echo
  echo "**Full changelog**: https://github.com/larmic/fwcheck/compare/$previous...$tag"
fi
