#!/bin/sh
# How many people use chill, from GitHub's own counters: scripts/stats.sh
#
# Downloads: each release binary download. The plugin downloads the binary once
# per computer and version, so a new install or an update counts once.
# Clones and views: GitHub keeps only the last 14 days.
#
# Needs gh, logged in as someone who can push to the repository.
set -eu
REPO="${1:-yerass11/chill}"

gh api "repos/$REPO" --jq '"Stars: \(.stargazers_count)   Forks: \(.forks_count)   Watchers: \(.subscribers_count)   Open issues: \(.open_issues_count)"'
echo
echo "Downloads by release:"
gh api "repos/$REPO/releases" --paginate --jq '.[] | "  \(.tag_name)  \(.published_at[:10])  \([.assets[] | select(.name != "checksums.txt") | .download_count] | add // 0) downloads   (\([.assets[] | select(.name != "checksums.txt") | "\(.name | ltrimstr("chill-")): \(.download_count)"] | join(", ")))"'
total=$(gh api "repos/$REPO/releases" --paginate --jq '[.[].assets[] | select(.name != "checksums.txt") | .download_count] | add // 0' | awk '{s+=$1} END {print s+0}')
echo "  Total: $total"
echo
gh api "repos/$REPO/traffic/clones" --jq '"Clones, last 14 days: \(.count) (\(.uniques) unique)"' 2>/dev/null || echo "Clones: needs push access"
gh api "repos/$REPO/traffic/views" --jq '"Page views, last 14 days: \(.count) (\(.uniques) unique visitors)"' 2>/dev/null || echo "Views: needs push access"
echo
echo "Where visitors came from (14 days):"
gh api "repos/$REPO/traffic/popular/referrers" --jq '.[] | "  \(.referrer): \(.count) views, \(.uniques) unique"' 2>/dev/null || true
