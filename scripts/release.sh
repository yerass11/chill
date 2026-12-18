#!/bin/sh
# Publishes a release: scripts/release.sh 0.1.0
#
# 1. runs the tests
# 2. builds chill for macOS and Linux (arm64 and amd64) into dist/
# 3. writes the version and checksums into the plugin, so that the plugin
#    downloads exactly these binaries, and commits that as "Release X"
# 4. tags vX, pushes, and creates the GitHub release with the binaries
#
# Needs: go, git, gh (logged in), a clean working tree on main.
set -eu

V="${1:-}"
V="${V#v}"
[ -n "$V" ] || { echo "Usage: scripts/release.sh VERSION (such as 0.1.0)" >&2; exit 2; }
cd "$(dirname "$0")/.."

[ -z "$(git status --porcelain)" ] || { echo "Commit or stash your changes first." >&2; exit 1; }
[ "$(git branch --show-current)" = main ] || { echo "Release from main." >&2; exit 1; }
git rev-parse -q --verify "refs/tags/v$V" >/dev/null && { echo "v$V already exists." >&2; exit 1; }

echo "Testing..."
go vet ./...
go test ./...

echo "Building $V..."
rm -rf dist
mkdir -p dist
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
	os=${target%/*}
	arch=${target#*/}
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.version=$V" \
		-o "dist/chill-$os-$arch" ./cmd/chill
done
(cd dist && shasum -a 256 chill-* > checksums.txt)
cat dist/checksums.txt

sum() { grep " chill-$1\$" dist/checksums.txt | cut -d' ' -f1; }
hook=plugin/bin/chill-hook
sed -i '' \
	-e "s/^VERSION=\"[^\"]*\"/VERSION=\"$V\"/" \
	-e "s/^SHA256_darwin_arm64=\"[^\"]*\"/SHA256_darwin_arm64=\"$(sum darwin-arm64)\"/" \
	-e "s/^SHA256_darwin_amd64=\"[^\"]*\"/SHA256_darwin_amd64=\"$(sum darwin-amd64)\"/" \
	-e "s/^SHA256_linux_arm64=\"[^\"]*\"/SHA256_linux_arm64=\"$(sum linux-arm64)\"/" \
	-e "s/^SHA256_linux_amd64=\"[^\"]*\"/SHA256_linux_amd64=\"$(sum linux-amd64)\"/" \
	"$hook"
for manifest in plugin/plugin.json plugin/.claude-plugin/plugin.json gemini-extension.json plugin.json; do
	sed -i '' "s/\"version\": \"[^\"]*\"/\"version\": \"$V\"/" "$manifest"
done
grep -q "VERSION=\"$V\"" "$hook" || { echo "Couldn't write the version into $hook" >&2; exit 1; }

git add "$hook" plugin/plugin.json plugin/.claude-plugin/plugin.json gemini-extension.json plugin.json
git commit -q -m "Release $V" -m "Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>"
git tag -a "v$V" -m "chill $V"
git push origin main "v$V"

notes=$(mktemp)
cat >"$notes" <<EOF
Install or update the plugin:

- **Claude Code:** \`/plugin marketplace add yerass11/chill\`, then \`/plugin install chill@chill\` (to update: \`/plugin marketplace update chill\`)
- **Codex:** \`codex plugin marketplace add yerass11/chill\`, then install chill from \`/plugins\` and trust its hooks in \`/hooks\` (to update: \`codex plugin marketplace upgrade chill\`)
- **Gemini CLI (beta):** \`gemini extensions install https://github.com/yerass11/chill\` (to update: \`gemini extensions update chill\`)
- **Antigravity:** \`git clone https://github.com/yerass11/chill ~/.gemini/config/plugins/chill\` (to update: \`git -C ~/.gemini/config/plugins/chill pull\`)
- **Copilot CLI:** \`copilot plugin marketplace add yerass11/chill\`, then \`copilot plugin install chill@chill\`
- **Command only:** \`curl -fsSL https://raw.githubusercontent.com/yerass11/chill/main/install.sh | sh\`
EOF
gh release create "v$V" dist/chill-* dist/checksums.txt --title "chill $V" --notes-file "$notes" --generate-notes
rm -f "$notes"
echo "Released chill $V."
