#!/bin/sh
# Installs the chill command:
#   curl -fsSL https://raw.githubusercontent.com/yerass11/chill/main/install.sh | sh
#
# It downloads the binary for this computer from the latest GitHub release,
# checks it against the release's checksums and puts it in ~/.chill/bin.
# Set CHILL_VERSION=0.1.0 to install a given version.
set -eu

REPO="yerass11/chill"
DIR="${CHILL_HOME:-$HOME/.chill}/bin"

case "$(uname -s)" in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) echo "chill runs on macOS and Linux." >&2; exit 1 ;;
esac
case "$(uname -m)" in
	arm64 | aarch64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) echo "chill has no build for $(uname -m)." >&2; exit 1 ;;
esac

if [ -n "${CHILL_VERSION:-}" ]; then
	base="https://github.com/$REPO/releases/download/v${CHILL_VERSION#v}"
else
	base="https://github.com/$REPO/releases/latest/download"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "Downloading chill for $os/$arch..."
curl -fsSL -o "$tmp/chill" "$base/chill-$os-$arch"
curl -fsSL -o "$tmp/checksums.txt" "$base/checksums.txt"

want=$(grep " chill-$os-$arch\$" "$tmp/checksums.txt" | cut -d' ' -f1)
if command -v shasum >/dev/null 2>&1; then
	got=$(shasum -a 256 "$tmp/chill" | cut -d' ' -f1)
else
	got=$(sha256sum "$tmp/chill" | cut -d' ' -f1)
fi
if [ -z "$want" ] || [ "$got" != "$want" ]; then
	echo "The download doesn't match the release checksum; nothing was installed." >&2
	exit 1
fi

mkdir -p "$DIR"
chmod +x "$tmp/chill"
mv "$tmp/chill" "$DIR/chill"
echo "Installed $("$DIR/chill" version) in $DIR/chill"

on_path() { case ":$PATH:" in *":$1:"*) return 0 ;; esac; return 1; }
if on_path "$DIR"; then
	:
elif [ -d "$HOME/.local/bin" ] && on_path "$HOME/.local/bin"; then
	ln -sf "$DIR/chill" "$HOME/.local/bin/chill"
	echo "Linked it as ~/.local/bin/chill."
else
	echo "Add it to your PATH, for example in ~/.zshrc:"
	echo "  export PATH=\"$DIR:\$PATH\""
fi

cat <<'EOF'

To make your agents' builds wait their turn automatically, add the plugin:
  Claude Code:  /plugin marketplace add yerass11/chill
                /plugin install chill@chill
  Codex:        codex plugin marketplace add yerass11/chill
                then install chill from /plugins and trust its hooks in /hooks
EOF
