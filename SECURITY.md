# Security

## Reporting a vulnerability

Please report security problems privately through GitHub:
open the repository's **Security** tab and choose **Report a vulnerability**
(https://github.com/yerass11/chill/security/advisories/new).
Don't open a public issue for them.

You'll get an answer within a few days. Fixes go out as a new release, and the
plugin pins each release by its SHA-256 checksum.

## What chill does on your machine

- It reads the list of running processes to see which builds run.
- When an agent's command runs a shell script, it reads that script to see
  whether it starts a build. It never runs or keeps it.
- It keeps its queue and the last 1,000 waits in `~/.chill`.
- Its only network access is the plugin downloading the chill binary from this
  repository's GitHub releases, which it checks against a pinned SHA-256 sum.
- It sends no telemetry.

## Supported versions

Only the latest release gets fixes.
