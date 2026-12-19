# chill: heavy builds and tests beyond mobile

Date: 2026-12-19. Status: approved in chat (user picked "builds and tests").

## Why

Laptops overheat whenever several agents compile or run test suites at once,
not only for iOS and Android. Recognizing the common heavy commands of other
stacks widens chill's audience to anyone running parallel agents on a laptop.

## Goals

- These commands wait for a slot, from an agent (hook) and when run by hand
  (process list):
  - Rust: `cargo build|test|check|clippy|bench|nextest`
  - Go: `go build|test|install`
  - Docker: `docker build`, `docker buildx build|bake`, `docker compose build`,
    `docker-compose build`
  - Web builds: `next build`, `nuxt build|generate`, `vite build`, `astro build`,
    `ng build`, `webpack` (not `serve`), `turbo build|test`, `nx build|test|run-many`
  - Package scripts: `npm|pnpm|yarn|bun [run] build|test` and `build:*`, `test:*`
  - JS tests: `jest`, `vitest`, `playwright test`, `bun test`
  - Python tests: `pytest`, `python -m pytest`, `tox`
  - JVM: `mvn`/`mvnw` with goals
  - .NET: `dotnet build|test|publish|pack`
  - Bazel: `bazel|bazelisk build|test|coverage`
  - CMake: `cmake --build`
- Same queue, same limit (memory and heat). These jobs use no devices.

## Non-goals / anti-goals

- Never queue long-running commands: watch modes (`--watch`, `--watchAll`,
  `vitest watch|dev`, `--ui`), dev servers (`next dev`, `vite` alone,
  `webpack serve`), `cargo run`, `docker compose up`. A slot held forever
  would block every other build.
- Quick commands (`--version`, `--help`, `jest --listTests`,
  `pytest --collect-only`) stay instant.
- `make`, `tsc`, `ng test` (watch by default) stay out: too often light or
  long-running.
- No configuration file. `chill run -- <cmd>` stays the escape hatch.

## Approach

Picked: extend the existing classifier (one rule set) and make process
detection reuse it by turning a process's argv into the words a user would
type (`node …/node_modules/jest/bin/jest.js` → `jest`, `python -m pytest` →
`pytest`, Maven's java launcher → `mvn …`). Alternatives considered: a
separate rule table for processes (two lists drift apart), or detecting only
agent commands (manual builds would not count, against chill's promise).

## Positioning

README headline becomes "Keep your computer cool while AI agents build.";
mobile stays featured (simulators/emulators). Plugin and marketplace
descriptions follow. Release as 0.4.0.

## Left to the builder

Exact Kind names, wording, which wrapper interpreters to unwrap.
