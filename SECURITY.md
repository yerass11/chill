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
  whether it starts a build or turns on a simulator. It never runs or keeps it.
  For the same reason it reads a small file whose content the command uses as a
  simulator's id, as in `simctl boot $(cat sim.txt)`.
- In Claude Code, it reads the title of the chat at the end of its transcript, to
  say whose build or simulator others wait for. Nothing else in the chat is kept.
- It can keep a command from running: one that would turn on more simulators and
  emulators than the limit, and a background command that it asks the agent to
  start again in a way that waits by itself.
- It keeps its queue and the last 1,000 waits in `~/.chill`.
- Its only network access is the plugin downloading the chill binary from this
  repository's GitHub releases, which it checks against a pinned SHA-256 sum.
- It sends no telemetry.

## Supported versions

Only the latest release gets fixes.
