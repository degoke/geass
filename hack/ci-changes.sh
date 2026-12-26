#!/usr/bin/env bash
# Says which parts of the repository changed, so that CI runs only the jobs a change can affect (.github/workflows/ci.yml).
#
#   hack/ci-changes.sh <base>   # compares <base> with HEAD. With no base, or one this clone does not have, everything changed
#
# It prints go=, dashboard= and website=, each true or false. A path that no rule names counts as Go.
set -euo pipefail

report() { printf 'go=%s\ndashboard=%s\nwebsite=%s\n' "$1" "$2" "$3"; }

base="${1:-}"
if [ -z "$base" ] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
	report true true true
	exit 0
fi

# A release needs the Lint, Test and Build checks on its commit, and that commit changes only the changelog.
if git diff "$base" HEAD -- CHANGELOG.md | grep -E '^\+## \[[0-9]' >/dev/null; then
	report true true true
	exit 0
fi

files="$(git -c core.quotePath=false diff --name-only --no-renames "$base" HEAD)"
go=false dashboard=false website=false
while IFS= read -r file; do
	case "$file" in
	'') ;;
	.github/workflows/ci.yml | hack/ci-changes.sh) go=true dashboard=true website=true ;;
	# The website serves this script.
	scripts/install-cli.sh) go=true website=true ;;
	# Go tests compare these pages with the code.
	website/src/content/docs/docs/guides/templates.md | website/src/content/docs/docs/operations/mesh-networking.md) go=true website=true ;;
	website/*) website=true ;;
	dashboard-ui/*) dashboard=true ;;
	docs/* | office/* | .github/dependabot.yml) ;;
	*/*) go=true ;;
	*.md) ;;
	*) go=true ;;
	esac
done <<<"$files"
report "$go" "$dashboard" "$website"
