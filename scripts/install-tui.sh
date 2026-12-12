#!/bin/sh
# Installs vidego-tui, Vidego for the terminal, from a GitHub release.
#
#   curl -fsSL https://github.com/ast3rrr/vidego/releases/latest/download/install-tui.sh | sh
#   curl -fsSL https://github.com/ast3rrr/vidego/releases/latest/download/install-tui.sh | sh -s -- 1.2.3
#
# The first argument is a version (1.2.3 or v1.2.3); without one it installs
# the latest release. The program goes to ~/.local/bin, or to $VIDEGO_BIN_DIR.
# It runs on macOS and Linux; on Windows, download the .zip from the release.
# It checks the download against the release's SHA256SUMS before installing.
set -eu

repo=ast3rrr/vidego
base=https://github.com/$repo/releases

say() { printf '%s\n' "$*"; }
die() { printf 'install-tui: %s\n' "$*" >&2; exit 1; }

case ${1:-} in
-h | --help)
	say "Usage: install-tui.sh [VERSION]"
	say "Installs vidego-tui to \$VIDEGO_BIN_DIR, or ~/.local/bin. VERSION is like 1.2.3; the default is the latest release."
	exit 0
	;;
esac

case $(uname -s) in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "this script is for macOS and Linux. On Windows, download vidego-tui-<version>-windows-<arch>.zip from $base/latest" ;;
esac

case $(uname -m) in
x86_64 | amd64) arch=amd64 ;;
arm64 | aarch64) arch=arm64 ;;
*) die "there is no vidego-tui build for $(uname -m)" ;;
esac

if [ -n "${1:-}" ]; then
	version=${1#v}
	case $version in
	*[!0-9.]* | .* | *. | *..* | '') die "'$1' is not a version like 1.2.3" ;;
	esac
	url=$base/download/v$version
else
	url=$base/latest/download
fi

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL -o "$2" "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
else
	die "curl or wget is needed"
fi

if command -v sha256sum >/dev/null 2>&1; then
	hash_of() { sha256sum "$1" | cut -d ' ' -f 1; }
elif command -v shasum >/dev/null 2>&1; then
	hash_of() { shasum -a 256 "$1" | cut -d ' ' -f 1; }
else
	die "sha256sum or shasum is needed to check the download"
fi

tmp=$(mktemp -d "${TMPDIR:-/tmp}/vidego-tui.XXXXXX")
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Looking up the release..."
fetch "$url/SHA256SUMS" "$tmp/SHA256SUMS" || die "couldn't download SHA256SUMS from $url"

# The archive is named vidego-tui-<version>-<os>-<arch>.tar.gz; SHA256SUMS
# says which version is the latest.
suffix=-$os-$arch.tar.gz
name=$(awk -v suffix="$suffix" '
	{ n = $2; sub(/^\*/, "", n) }
	n ~ /^vidego-tui-[0-9]/ && length(n) > length(suffix) && substr(n, length(n) - length(suffix) + 1) == suffix { print n; exit }
' "$tmp/SHA256SUMS")
[ -n "$name" ] || die "this release has no vidego-tui for $os/$arch"
want=$(awk -v name="$name" '{ n = $2; sub(/^\*/, "", n) } n == name { print $1; exit }' "$tmp/SHA256SUMS")

say "Downloading $name..."
fetch "$url/$name" "$tmp/$name" || die "couldn't download $name"
got=$(hash_of "$tmp/$name")
[ "$got" = "$want" ] || die "$name doesn't match its checksum. Nothing was installed."

tar -xzf "$tmp/$name" -C "$tmp" vidego-tui || die "couldn't unpack $name"

dir=${VIDEGO_BIN_DIR:-$HOME/.local/bin}
mkdir -p "$dir" || die "couldn't create $dir"
cp "$tmp/vidego-tui" "$dir/.vidego-tui.$$" || die "couldn't write to $dir"
chmod 755 "$dir/.vidego-tui.$$"
mv -f "$dir/.vidego-tui.$$" "$dir/vidego-tui"

say "Installed $dir/vidego-tui ($name)."
case ":$PATH:" in
*":$dir:"*) ;;
*) say "$dir is not on your PATH. Add it, for example:  export PATH=\"$dir:\$PATH\"" ;;
esac
say "Run vidego-tui to start. yt-dlp is needed; the program offers to install it."
