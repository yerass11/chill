<p align="center"><img src="plugin/assets/icon.png" width="96" alt="chill"></p>

# chill

**Keep your computer cool while AI agents build, and get your memory back after.**

![Three agents start a build at the same moment: two run, the third waits for a free slot](docs/demo.gif)

*Real builds on a 24 GB MacBook: chill runs two at once and the iOS build waits 6 seconds for its turn.*

Run three coding agents at once and they all start a build or a test suite at
the same moment: `xcodebuild`, `./gradlew`, `cargo test`, `npm run build`,
`docker build`. The fans spin up, every build crawls, tests time out, and two
agents fight over the same simulator.

chill puts those builds in line. Heavy builds wait for their turn, as many run
at once as your memory and temperature allow, and each simulator or emulator
serves one build at a time. Your agents' commands run unchanged: they just
start a little later when the computer is busy. Small jobs, like one test file,
don't wait at all. And an agent can't turn on a third simulator on a computer
that has memory for two.

And when the builds are done, their tools stay: simulators, emulators and Gradle
daemons nobody uses. chill shows what they hold and gives it back:

```
$ chill
chill 0.5.0 · 24 GB of memory · 7.0 GB free · 12.6 GB in swap

Left running by your tools:
  Gradle daemon  8.11.1                   6.0 GB  idle for 5m
  iOS simulator  iPhone 17 Pro Max        2.6 GB  no build uses it
  iOS simulator  iPad Pro 13-inch (M5)    2.4 GB  no build uses it

Everything else:
  AI agents, 11 sessions    1.7 GB  with their MCP servers
  ...

chill tidy gives back up to 11.1 GB.
```

*A real 24 GB MacBook with no build running.*

- **Zero setup.** Add the plugin to Claude Code, Codex, GitHub Copilot CLI,
  Antigravity or Gemini CLI. That's it. It also works in apps that run these
  agents, such as T3 Code.
- **Nothing changes in your commands.** chill only decides *when* a build
  starts. It never rewrites or approves anything. It sends a command back to the
  agent in two cases: a background command that has to wait, which the agent
  starts again in a way that waits by itself, and one that would turn on more
  simulators than the computer has memory for.
- **Small jobs don't wait.** One to three test files named one by one, and unit
  tests and builds that took under 20 seconds lately, run beside the builds.
- **A stuck build doesn't hold up the rest.** One that has done nothing for 3
  minutes loses its place, and an agent that stops its own stuck build starts
  the next one at once.
- **Builds and tests of every common stack.**
  - iOS and Android: `xcodebuild`, Gradle, `swift build`/`test`, `flutter`,
    `fastlane`, `react-native`, `expo`, plus one build per simulator or emulator.
  - Rust `cargo build`/`test`/`check`/`clippy`, Go `go build`/`test`, Docker
    `docker build` and `compose build`.
  - Web: `next`, `vite`, `nuxt`, `astro` and `ng build`, webpack, Turborepo,
    Nx, and the `build` and `test` scripts of `npm`, `pnpm`, `yarn` and `bun`.
  - Tests: Jest, Vitest, Playwright, `bun test`, pytest, tox.
  - Maven, `dotnet build`/`test`, Bazel, `cmake --build`.

  chill also finds the build inside a shell script the command runs
  (`bash scripts/verify.sh`), a loop, or `bash -c`. For a `make` target, use
  `chill run -- make build`. A fastlane lane that only sends texts, pictures or
  a finished build to a store isn't a build: chill reads the `Fastfile`.

  Watch modes and servers never wait: `--watch`, `next dev`, `npm start`,
  `cargo run`, `docker compose up` run right away.
- **No pile of simulators.** At most one simulator or emulator per 12 GB of
  memory is on, and never fewer than two are allowed. The agent that wants one
  more hears which are on, who uses them and which one it may turn off.
- **Counts what really runs.** chill reads the process list, so builds you
  start by hand count too, and a build that is stopped or crashes never leaves
  a stuck turn behind.
- **Fails open.** If anything goes wrong, the command simply runs.
- **Small.** One binary, no daemon, no account, no telemetry.

## Install

**Claude Code**

```
/plugin marketplace add yerass11/chill
/plugin install chill@chill
```

or, from a terminal, in one step:

```sh
claude plugin install chill --marketplace yerass11/chill
```

**Codex**

```
codex plugin marketplace add yerass11/chill
```

Then install **chill** from `/plugins` and trust its hooks in `/hooks`.

**GitHub Copilot CLI**

```sh
copilot plugin marketplace add yerass11/chill
copilot plugin install chill@chill
```

**Antigravity**

```sh
git clone https://github.com/yerass11/chill ~/.gemini/config/plugins/chill
```

Then restart Antigravity; chill shows up in **Plugins > Installed**. To update:
`git -C ~/.gemini/config/plugins/chill pull`.

**Gemini CLI**

```sh
gemini extensions install https://github.com/yerass11/chill
```

The plugin downloads the `chill` binary for your computer the first time a
session starts (macOS or Linux, Apple silicon, Intel, arm64 or x86-64) and
checks it against the checksum in the plugin.

**Just the command**, for your terminal and scripts:

```sh
curl -fsSL https://raw.githubusercontent.com/yerass11/chill/main/install.sh | sh
```

## What you'll see

Nothing, most of the time. When the computer is busy, an agent's build waits
with *Waiting for a free build slot (chill)* and starts as soon as there is
room. To see the queue, and which chat holds it up:

```
$ chill status
chill 0.6.0 · up to 2 builds at a time (24 GB of memory)

Running (2):
  xcodebuild -scheme App -destination platform=iOS Simulator,name=iPhone 17 test  [iPhone 17]  2m14s  for Checkout screen
  gradle assembleDebug  35s  for shop-android

Waiting (1):
  1. gradle connectedDebugAndroidTest  [all Android devices]  41s  for Login tests

Recent waits:
  Dec 18 14:02  waited 1m12s  xcodebuild -scheme App build
                      behind gradle assembleDebug (shop-android, for 1m30s)
```

The names are the titles of your Claude Code chats, and the project's folder for
other agents.

## How many builds run at once

About one per 12 GB of memory, from 1 to 4:

| Memory | Builds at once |
|---|---|
| under 24 GB | 1 |
| 24–35 GB | 2 |
| 36–47 GB | 3 |
| 48 GB or more | 4 |

That is the most that may run. A second build also has to fit in the memory that
is really free: otherwise it would go to swap and slow down both. chill starts
from [measured sizes](https://github.com/yerass11/build-memory) of typical
builds and remembers how much yours take. One build may always run.

When macOS reports the computer is getting hot, chill lets one fewer build
run, and only one when it's hot or memory is low. Set your own number with
`CHILL_MAX`; chill then follows it whatever the memory.

### What takes no place

- **Small jobs.** One to three test files named one by one (`pytest
  tests/test_cart.py`), and Go, Python, JavaScript and Swift jobs whose last runs
  in that folder all took under 20 seconds and 1 GB. At most four run at a time,
  and one that runs longer than a minute counts as a build after all. App builds
  always take turns.
- **Stuck builds.** chill watches the processor time of a build, its simulators
  and the Gradle daemon. After 3 minutes of next to nothing, the build loses its
  place until it works again; its simulator stays taken. chill never stops it.

## Getting memory back

`chill` lists what holds memory, and `chill tidy` shuts down what nothing uses:

- **Simulators and emulators**, unless a build uses them or an agent worked with
  them (`simctl`, `adb`, `idb`, `maestro`) in the last 15 minutes. `--all`
  includes the latter. chill can't see what you use by hand, so look at
  `chill tidy --dry-run` first.
- **Gradle daemons** and their Kotlin compilers, when every daemon's own log
  says it is idle. The next Gradle build starts a new one, which takes a little
  longer.

Nothing is shut down on its own. With `CHILL_TIDY=1`, when memory is short
before an agent's build, chill stops Gradle daemons that have been idle for 5
minutes; never simulators or emulators.

The sizes are footprints, as in Activity Monitor: they include memory that
macOS has compressed or moved to swap.

## Simulators and emulators

A build that names a device waits until no other build uses it:

- iOS: the simulators in `xcodebuild -destination` (by `name=` or `id=`).
- Android: `connected…` and `install…` Gradle tasks use the device in
  `ANDROID_SERIAL`, or all connected devices when it isn't set.

### How many may be on

One that is on holds memory whether a build uses it or not, so chill limits them:
one per 12 GB of memory, and at least two (16 or 24 GB: 2, 36 GB: 3, 64 GB: 5).
Simulators and emulators count together, also those you start by hand.

When an agent's command would turn on one more, chill doesn't run it and answers
at once:

```
chill: this was not run. With it, more than 2 simulators and emulators would be
on, and that is the most for this computer (24 GB of memory). On now:
- iPhone 17, 2.1 GB, an agent used it 3m ago (Checkout screen)
- iPad Pro 13-inch (M5), 2.4 GB, nothing has used it lately. Unless the user is
  looking at it, you may turn it off: xcrun simctl shutdown 10CFC0F1-...
```

This covers `simctl boot`, `emulator -avd`, tests with `xcodebuild -destination`
and the simulator panel of the Claude app, also in loops and in scripts chill can
read. Where it can't tell beforehand, as with Xcode or a script that picks a
device itself, Claude Code hears about it right after. chill turns nothing off
on its own. Set your own number with `CHILL_MAX_DEVICES`, or 0 for no limit.

A simulator can also grow: a fresh one takes 2 to 3 GB, and two that had been
running tests held 13 GB each on our Mac. When one is over 6 GB, chill advises
the chat that uses it to restart it (Claude Code).

## Commands

| Command | What it does |
|---|---|
| `chill` | What holds memory, and how much can be given back |
| `chill tidy` | Shut down simulators, emulators and Gradle daemons that nothing uses. `--dry-run` only lists them, `--all` includes devices an agent used a moment ago |
| `chill stats` | Memory given back and builds that took turns on this computer. `--json` for scripts |
| `chill status` | What runs, what waits, and how many builds fit. `--json` for scripts |
| `chill run -- CMD` | Make any other command (a `make` target, say) wait for its turn. `--label` names it, `--device` reserves a device |
| `chill wait N; CMD` | For agents: a command in the background waits for its turn with ticket N |
| `chill version` | The installed version |

## Settings

| Variable | Effect |
|---|---|
| `CHILL_MAX=N` | Allow N builds at once |
| `CHILL_MAX_DEVICES=N` | Allow N simulators and emulators to be on at once; 0 for no limit |
| `CHILL_MAX_WAIT=30m` | The longest an agent's command waits before it runs anyway |
| `CHILL_TIDY=1` | When memory is short before an agent's build, stop Gradle daemons idle for 5 minutes |
| `CHILL_DISABLE=1` | Turn chill off |

## How it works

The plugin adds three hooks to your agent (Gemini CLI calls them SessionStart,
BeforeTool and AfterTool):

1. **At session start**, it makes sure the `chill` binary is installed.
2. **Before each shell command**, `chill hook` looks at the command. If it
   doesn't start a heavy build, it returns at once. If it does, chill puts it
   in one first-come, first-served queue shared by every agent, terminal and
   script on the computer, and returns when it's the command's turn. The
   command then runs exactly as the agent wrote it. Claude Code says which
   commands go to the background: if such a one has waited 15 seconds, chill
   sends it back once with a ticket. The agent starts it again as `chill wait 17;
   <command>`, which waits by itself and keeps its place in line.
   If your permission rules ask about it, allow `Bash(~/.chill/bin/chill wait:*)`.
   A command that would turn on too many simulators or emulators isn't run
   either: the agent gets the reason instead. In Claude Code the hook also runs
   before the calls of its simulator panel.
3. **After each shell command**, `chill hook-done` gives the turn back if the
   command was a build, so a build that ends in a few seconds doesn't keep its
   place.

chill doesn't keep track of builds itself. It reads the process list: a
command that got its turn holds a place for up to two minutes until its build
shows up or its command ends, and from then on the running build is what counts.
A command that first stops a running build (`kill`, `pkill`, `killall`) takes
over the place of that build.
A script with a build inside holds its place until it ends, or until it has run
no build for ten minutes. The queue lives in
`~/.chill/state`, guarded by a file lock.

## Uninstall

- Claude Code: `/plugin uninstall chill@chill`
- Codex: remove chill in `/plugins`
- Gemini CLI: `gemini extensions uninstall chill`
- Copilot CLI: `copilot plugin uninstall chill`
- Antigravity: `rm -rf ~/.gemini/config/plugins/chill`, then restart it
- The binary and the queue: `rm -rf ~/.chill`

## Privacy

chill sends nothing anywhere. The only network access is the plugin
downloading the `chill` binary from this repository's GitHub releases.

## Credits

Inspired by [xq](https://github.com/freddi-kit/xq), a build queue and
simulator lender for iOS on macOS. chill brings the idea to Android and Linux
and makes it work without any setup in the agent.

## License

MIT
