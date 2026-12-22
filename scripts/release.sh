#!/bin/sh
# Tags a release of fwcheck and pushes the tag; CI builds the binaries and creates the GitHub release.
# Used by `make release` and `make pre-release`.
#
# Usage: scripts/release.sh release | pre-release
#   release      vX.Y.Z, suggested: the next minor version after the newest release
#   pre-release  vX.Y.Z-rc.N, suggested: the next rc of the version being prepared
#
# It suggests a version, asks for it and for a confirmation, and only tags a clean main that is
# the same as origin/main. DRY_RUN=1 shows what it would do without tagging or pushing.
set -eu

kind=${1:-}
case "$kind" in
  release | pre-release) ;;
  *) echo "usage: $0 release|pre-release" >&2; exit 2 ;;
esac

die() { echo "release: $*" >&2; exit 1; }

# the newest release (without -suffix) and the newest tag of any kind, by version
latest_release=$(git tag --list 'v[0-9]*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' | head -n 1 || true)
latest_any=$(git tag --list 'v[0-9]*' --sort=-v:refname | grep -E '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' | head -n 1 || true)

# next_minor v1.2.3 → v1.3.0; none yet → v0.1.0
next_minor() {
  [ -n "$1" ] || { echo v0.1.0; return; }
  echo "$1" | awk -F'[v.]' '{ printf "v%d.%d.0\n", $2, $3 + 1 }'
}

if [ "$kind" = release ]; then
  suggestion=$(next_minor "$latest_release")
  case "$latest_any" in
    # a release candidate of a version that has no release yet: release that version
    *-rc.*) base=${latest_any%%-*}; git rev-parse -q --verify "refs/tags/$base" >/dev/null || suggestion=$base ;;
  esac
  pattern='^v[0-9]+\.[0-9]+\.[0-9]+$'
else
  case "$latest_any" in
    *-rc.*)
      base=${latest_any%%-*}
      if git rev-parse -q --verify "refs/tags/$base" >/dev/null; then
        suggestion="$(next_minor "$latest_release")-rc.1"
      else
        n=${latest_any##*-rc.}
        suggestion="$base-rc.$((n + 1))"
      fi
      ;;
    *) suggestion="$(next_minor "$latest_release")-rc.1" ;;
  esac
  pattern='^v[0-9]+\.[0-9]+\.[0-9]+-[0-9A-Za-z.]+$'
fi

# only a clean main that is the same as origin/main
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || die "not on main"
[ -z "$(git status --porcelain)" ] || die "the working tree has changes; commit or stash them first"
git fetch -q origin main --tags || die "cannot fetch origin"
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] ||
  die "main is not the same as origin/main; push or pull first, so CI tests what you tag"

echo "Newest release:     ${latest_release:-none}"
echo "Newest tag:         ${latest_any:-none}"
echo "Commit to tag:      $(git log -1 --format='%h %s')"
printf 'Version [%s]: ' "$suggestion"
read -r version || version=""
version=${version:-$suggestion}

echo "$version" | grep -Eq "$pattern" || die "$version is not a $kind version (like $suggestion)"
if git rev-parse -q --verify "refs/tags/$version" >/dev/null; then die "$version exists already"; fi

note="a release: GitHub marks it as latest, the guide downloads it"
[ "$kind" = pre-release ] && note="a pre-release: not marked as latest, download it by its version"
printf 'Tag %s as %s (%s) and push the tag? [y/N] ' "$(git rev-parse --short HEAD)" "$version" "$note"
read -r answer || answer=""
case "$answer" in
  y | Y | yes) ;;
  *) echo "nothing tagged"; exit 1 ;;
esac

if [ "${DRY_RUN:-}" = 1 ]; then
  echo "DRY_RUN: would run: git tag -a $version -m \"fwcheck $version\" && git push origin $version"
  exit 0
fi
git tag -a "$version" -m "fwcheck $version"
git push origin "$version"
echo "Pushed $version. CI tests it and creates the release: https://github.com/larmic/fwcheck/actions"
