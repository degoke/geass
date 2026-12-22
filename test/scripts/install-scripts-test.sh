#!/usr/bin/env sh
# Tests scripts/install-cli.sh against a release laid out in a directory (GEASS_DOWNLOAD_BASE
# with a file:// address), so nothing is downloaded and nothing is installed outside a temporary directory.
#
#   sh test/scripts/install-scripts-test.sh
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
scripts="$here/../../scripts"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) echo "SKIP: unsupported architecture $(uname -m)"; exit 0 ;;
esac
case "$(uname -s)" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) echo "SKIP: unsupported system $(uname -s)"; exit 0 ;;
esac

failures=0
pass() { echo "ok   - $1"; }
fail() { echo "FAIL - $1"; failures=$((failures + 1)); }

sha() {
	if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

# A release: a fake command line and the checksums that list it.
release="$work/release"
mkdir -p "$release"
printf '#!/bin/sh\necho "fake geass cli $*"\n' >"$release/geass-cli-$os-$arch"
(cd "$release" && sha geass-cli-* >SHA256SUMS)
base="file://$release"

# --- install-cli.sh
dir="$work/bin1"
if out="$(GEASS_DOWNLOAD_BASE="$base" GEASS_INSTALL_DIR="$dir" sh "$scripts/install-cli.sh" 2>&1)"; then
	[ -x "$dir/geass" ] && [ "$("$dir/geass" hi)" = "fake geass cli hi" ] && pass "install-cli.sh installs a checked binary" || fail "install-cli.sh installed a binary that does not run"
	case "$out" in *"Checked geass-cli-$os-$arch against SHA256SUMS"*) pass "install-cli.sh says it checked" ;; *) fail "install-cli.sh did not say it checked: $out" ;; esac
else
	fail "install-cli.sh failed on a good release: $out"
fi

# A binary that was changed after the checksums were written is refused, and nothing is installed.
tampered="$work/tampered"
cp -R "$release" "$tampered"
printf '# changed\n' >>"$tampered/geass-cli-$os-$arch"
dir="$work/bin2"
if out="$(GEASS_DOWNLOAD_BASE="file://$tampered" GEASS_INSTALL_DIR="$dir" sh "$scripts/install-cli.sh" 2>&1)"; then
	fail "install-cli.sh accepted a binary that does not match SHA256SUMS"
else
	[ ! -e "$dir/geass" ] && pass "install-cli.sh refuses a mismatch and installs nothing" || fail "install-cli.sh left a file after a mismatch"
	case "$out" in *"does not match SHA256SUMS"*) pass "install-cli.sh names the mismatch" ;; *) fail "install-cli.sh gave no reason for the mismatch: $out" ;; esac
fi

# No checksums at all is refused too: a download that cannot be checked is not installed.
nosums="$work/nosums"
cp -R "$release" "$nosums"
rm "$nosums/SHA256SUMS"
dir="$work/bin3"
if GEASS_DOWNLOAD_BASE="file://$nosums" GEASS_INSTALL_DIR="$dir" sh "$scripts/install-cli.sh" >/dev/null 2>&1; then
	fail "install-cli.sh installed without a SHA256SUMS file"
else
	[ ! -e "$dir/geass" ] && pass "install-cli.sh refuses a release with no SHA256SUMS" || fail "install-cli.sh left a file without checksums"
fi

# A file the checksums do not list is refused.
unlisted="$work/unlisted"
cp -R "$release" "$unlisted"
grep -v "geass-cli-" "$release/SHA256SUMS" >"$unlisted/SHA256SUMS" || true
dir="$work/bin4"
if GEASS_DOWNLOAD_BASE="file://$unlisted" GEASS_INSTALL_DIR="$dir" sh "$scripts/install-cli.sh" >/dev/null 2>&1; then
	fail "install-cli.sh installed a file SHA256SUMS does not list"
else
	pass "install-cli.sh refuses a file SHA256SUMS does not list"
fi


if [ "$failures" -ne 0 ]; then
	echo "$failures check(s) failed"
	exit 1
fi
echo "all install script checks passed"
