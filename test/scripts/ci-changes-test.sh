#!/usr/bin/env bash
# Tests hack/ci-changes.sh in a repository of its own.
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cd "$work"
git init -q
git config user.name test
git config user.email test@example.com
git config commit.gpgsign false
echo '## [Unreleased]' >CHANGELOG.md
git add . && git commit -qm base
base="$(git rev-parse HEAD)"
failed=0

check() { # check <what> <go dashboard website> [base]
	local got
	got="$(bash "$root/hack/ci-changes.sh" "${3-$base}" | cut -d= -f2 | tr '\n' ' ' | sed 's/ $//')"
	if [ "$got" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: got '$got', want '$2'"; failed=1; fi
}
changed() { # changed <want> <file>...
	local want="$1" file
	shift
	git reset -q --hard "$base"
	for file in "$@"; do mkdir -p "$(dirname "$file")" && echo change >>"$file"; done
	git add . && git commit -qm change
	check "$*" "$want"
}

changed "false false false" docs/a.md office/todo.md README.md CHANGELOG.md .github/dependabot.yml
changed "false false true" website/src/pages/index.astro
changed "false true false" dashboard-ui/package.json
changed "false true true" dashboard-ui/src/a.jsx website/package.json
changed "true false false" internal/cli/mcp.go
changed "true false false" go.mod
changed "true false false" internal/dashboard/README.md
changed "true false false" .github/workflows/release.yml
changed "true false false" docs/a.md something-new
changed "true false true" scripts/install-cli.sh
changed "true true true" .github/workflows/ci.yml
changed "true true true" hack/ci-changes.sh

git reset -q --hard "$base"
mkdir docs && echo a >docs/a.go && git add . && git commit -qm add
moved="$(git rev-parse HEAD)"
mkdir pkg && git mv docs/a.go pkg/a.go && git commit -qm move
check "a file moved out of docs" "true false false" "$moved"

git reset -q --hard "$base"
printf '## [Unreleased]\n\n## [0.2.0] - 2026-01-01\n' >CHANGELOG.md
git commit -qam release
check "a release" "true true true"
check "no base" "true true true" ""
check "a base that is not in the clone" "true true true" 0000000000000000000000000000000000000001
check "nothing changed" "false false false" HEAD

# Every page of the website that a Go test reads has to run the Go tests.
pages="$(grep -rhoE '"(\.\./)+(website|docs|dashboard-ui)/[^"]+"' "$root" --include='*_test.go' | tr -d '"' | sed 's#^\(\.\./\)*##' | sort -u)"
for page in $pages; do
	git reset -q --hard "$base"
	mkdir -p "$(dirname "$page")" && echo change >"$page" && git add . && git commit -qm page
	got="$(bash "$root/hack/ci-changes.sh" "$base")"
	if grep -qx go=true <<<"$got"; then echo "ok   $page is read by a Go test"; else echo "FAIL $page is read by a Go test, and does not run them"; failed=1; fi
done
exit $failed
