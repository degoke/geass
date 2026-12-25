#!/usr/bin/env bash
# Publishes sdk/go of a Geass release to its public repository, github.com/degoke/geass-go, with the version of the
# release. The release workflow runs this. See docs/releasing.md.
#
#   hack/publish-go-sdk.sh v0.2.0             # commit, tag and push the SDK of the tag v0.2.0
#   hack/publish-go-sdk.sh v0.2.0 --dry-run   # the same with the SDK of HEAD, and push nothing
#
# A version that is already published is left alone, so a release can run again. It is never changed: Go keeps a copy of
# each version that anyone downloaded, and refuses a different one.
#
# GO_SDK_REMOTE is the repository to publish to.
set -euo pipefail

cd "$(dirname "$0")/.."

remote="${GO_SDK_REMOTE:-git@github.com:degoke/geass-go.git}"

die() { echo "publish-go-sdk: $*" >&2; exit 1; }

[ "$#" -eq 1 ] || { [ "$#" -eq 2 ] && [ "$2" = --dry-run ]; } || die "usage: hack/publish-go-sdk.sh vMAJOR.MINOR.PATCH [--dry-run]"
tag="$1"
dry_run="${2:-}"
hack/release.sh check "$tag"

source="refs/tags/$tag"
[ -z "$dry_run" ] || source=HEAD
git rev-parse --verify --quiet "$source^{commit}" >/dev/null || die "there is no tag $tag here"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
sdk="$work/sdk"

git clone --quiet "$remote" "$sdk" || die "could not clone $remote"
git -C "$sdk" rm -rq --ignore-unmatch .
git archive "$source:sdk/go" | tar -x -C "$sdk"

major="${tag#v}"
major="${major%%.*}"
[ "$major" -lt 2 ] || grep -q "^module .*/v$major\$" "$sdk/go.mod" ||
	die "Go needs a module path that ends in /v$major for $tag: change it in sdk/go/go.mod"

sed -i.bak "s/^const SDKVersion = .*/const SDKVersion = \"${tag#v}\"/" "$sdk/client.go"
rm "$sdk/client.go.bak"
grep -qx "const SDKVersion = \"${tag#v}\"" "$sdk/client.go" || die "sdk/go/client.go has no SDKVersion to set"

(cd "$sdk" && GOWORK=off go vet ./... && GOWORK=off go test ./...)

git -C "$sdk" add -A
if git -C "$sdk" rev-parse --verify --quiet "refs/tags/$tag" >/dev/null; then
	[ "$(git -C "$sdk" write-tree)" = "$(git -C "$sdk" rev-parse "$tag^{tree}")" ] ||
		die "$tag is already published with other contents, and a published version cannot change: release a newer one"
	echo "The Go SDK $tag is already published."
	exit 0
fi

# The repository is public, so its commits do not carry the address of the person who releases.
git -C "$sdk" config user.name "github-actions[bot]"
git -C "$sdk" config user.email "41898282+github-actions[bot]@users.noreply.github.com"
git -C "$sdk" config commit.gpgsign false
git -C "$sdk" config tag.gpgsign false
git -C "$sdk" commit --quiet --allow-empty -m "Geass $tag"
git -C "$sdk" tag -a "$tag" -m "Geass $tag"

# Both or neither: a commit without its tag is a version that nobody can install.
git -C "$sdk" push --quiet --atomic ${dry_run:+--dry-run} origin HEAD "refs/tags/$tag" || die "could not push to $remote"
if [ -n "$dry_run" ]; then
	echo "Dry run: the Go SDK $tag is ready, and nothing was published."
else
	echo "Published the Go SDK $tag. Install it with: go get github.com/degoke/geass-go@$tag"
fi
