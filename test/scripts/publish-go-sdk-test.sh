#!/usr/bin/env bash
# Tests hack/publish-go-sdk.sh with repositories in a temporary directory, so nothing is published. It needs Go.
#
#   bash test/scripts/publish-go-sdk-test.sh
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL="$work/gitconfig" GIT_CONFIG_NOSYSTEM=1
git config --global user.name "A Maintainer"
git config --global user.email "maintainer@example.com"
git config --global init.defaultBranch main

failures=0
pass() { echo "ok   - $1"; }
fail() { echo "FAIL - $1"; failures=$((failures + 1)); }
check() { local what="$1"; shift; if "$@" >"$work/out" 2>&1; then pass "$what"; else fail "$what"; cat "$work/out"; fi; }
refuses() { # refuses WHAT REASON COMMAND: it fails, and says the reason
	local what="$1" reason="$2"; shift 2
	if ! "$@" >"$work/out" 2>&1 && grep -qF "$reason" "$work/out"; then pass "$what"; else fail "$what"; cat "$work/out"; fi
}

# A Geass with the files of this checkout, and a public repository that has one commit and an old file.
geass="$work/geass"
mkdir -p "$geass/hack" "$geass/sdk"
cp "$root/hack/release.sh" "$root/hack/publish-go-sdk.sh" "$geass/hack/"
cp -R "$root/sdk/go" "$geass/sdk/go"
git -C "$geass" init -q
git -C "$geass" add -A
git -C "$geass" commit -qm "Geass"

public="$work/public.git"
git init -q --bare "$public"
git clone -q "$public" "$work/first" 2>/dev/null
echo old >"$work/first/removed.go"
git -C "$work/first" add -A
git -C "$work/first" commit -qm "First"
git -C "$work/first" push -q origin HEAD
export GO_SDK_REMOTE="$public"

publish() { "$geass/hack/publish-go-sdk.sh" "$@"; }
in_public() { git -C "$public" "$@"; }
first="$(in_public rev-parse main)"

check "a dry run needs no tag" publish v0.2.0 --dry-run
check "a dry run publishes nothing" test "$(in_public rev-parse main) $(in_public tag -l)" = "$first "
refuses "a release needs its tag" "there is no tag v0.2.0" publish v0.2.0
refuses "a version must be a release tag" "is not a release tag" publish 0.2.0 --dry-run
refuses "version 2 needs its own module path" "ends in /v2" publish v2.0.0 --dry-run

git -C "$geass" tag -a v0.2.0 -m "Geass v0.2.0"
check "a release is published" publish v0.2.0
check "the tag is the tip of main" test "$(in_public rev-parse 'v0.2.0^{commit}')" = "$(in_public rev-parse main)"
check "the history is kept" test "$(in_public rev-parse main~1)" = "$first"
check "the code says its version" grep -qx 'const SDKVersion = "0.2.0"' <(in_public show v0.2.0:client.go)
check "only the version differs from sdk/go" test "$(diff <(git -C "$geass" show v0.2.0:sdk/go/client.go) <(in_public show v0.2.0:client.go) | grep -c '^[<>]')" = 2
check "the files are those of sdk/go" test "$(in_public ls-tree -r --name-only v0.2.0)" = "$(git -C "$geass" ls-tree -r --name-only v0.2.0:sdk/go)"
bot="41898282+github-actions[bot]@users.noreply.github.com"
check "the maintainer's address is not published" test "$(in_public log -1 --format='%ae %ce' main) $(in_public for-each-ref --format='%(taggeremail)' refs/tags)" = "$bot $bot <$bot>"

published="$(in_public rev-parse main v0.2.0)"
check "the same release can run again" publish v0.2.0
check "and changes nothing" test "$(in_public rev-parse main v0.2.0)" = "$published"

echo "// A change." >>"$geass/sdk/go/apps.go"
git -C "$geass" commit -qam "Change the SDK"
git -C "$geass" tag -f -a v0.2.0 -m "Moved" >/dev/null
refuses "a published version does not change" "already published with other contents" publish v0.2.0
check "and is still there" test "$(in_public rev-parse main v0.2.0)" = "$published"

git -C "$geass" tag -a v0.3.0-rc.1 -m "Geass v0.3.0-rc.1"
check "a pre-release is published" publish v0.3.0-rc.1
check "with its own version" grep -qx 'const SDKVersion = "0.3.0-rc.1"' <(in_public show v0.3.0-rc.1:client.go)

[ "$failures" -eq 0 ] || { echo "$failures checks failed"; exit 1; }
echo "all Go SDK publishing checks passed"
