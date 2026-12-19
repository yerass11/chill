# Heavy builds and tests beyond mobile — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** chill queues heavy builds and test runs of Rust, Go, Docker, web, JS/Python tests, JVM, .NET, Bazel and CMake, from agents and by hand.

**Architecture:** One rule set in `internal/detect/classify.go` (`classifySegment`). Process detection (`procs.go`) turns a process argv into the words a user would type and asks the same rules; xcodebuild/Gradle keep their special paths.

**Tech Stack:** Go, standard library only.

**Spec:** docs/superpowers/specs/2026-12-19-heavy-builds-beyond-mobile-design.md

## Global Constraints

- Never queue long-running commands: `--watch`, `--watchAll`, `vitest watch|dev`, `--ui`, dev servers, `cargo run`, `docker compose up`.
- Quick flags stay instant: `--version`, `-V`, `--help`, `-h`, `jest --listTests`, `pytest --collect-only`.
- `make`, `tsc`, `ng test` are not heavy.
- New jobs use no devices. Existing mobile behaviour and tests unchanged.

## Review Focus

- `npm run dev`, `npm start`, `vite` (dev server), `next dev`: must stay light.
- `npx jest --watch`, `npm test -- --watch`: light (watch flag after `--`).
- `npm run build` → its child `node …/next build` counts once (nested dedupe).
- A user's `jest --watch` in a terminal must not take a slot (process side).
- `go vet`, `go run`, `cargo run`, `cargo fmt`: light.

---

### Task 1: Classify agent commands

**Files:** Modify `internal/detect/classify.go`; Test `internal/detect/classify_test.go`

**Interfaces:** Produces `classifySegment(seg []string) (kind string, words []string, env map[string]string)` recognizing the new tools. Kinds: `rust`, `go`, `docker`, `web`, `js-test`, `python`, `jvm`, `dotnet`, `bazel`, `cmake`, `script` (package-manager scripts).

- [ ] Step 1: Add cases to `TestClassifyHeavyCommands` (kind, nil devices): `cargo build --release`→rust, `cargo test`→rust, `cargo nextest run`→rust, `go test ./...`→go, `docker build -t app .`→docker, `docker buildx build .`→docker, `docker compose build`→docker, `docker-compose build`→docker, `npx next build`→web, `vite build`→web, `npx turbo build`→web, `npx nx run-many -t test`→web, `npm run build`→script, `pnpm build`→script, `yarn test`→script, `npm test`→script, `bun run test:unit`→script, `bun test`→js-test, `npx jest src/a.test.ts`→js-test, `npx vitest run`→js-test, `npx vitest`→js-test, `npx playwright test`→js-test, `pytest -x`→python, `python3 -m pytest tests`→python, `uv run pytest`→python, `tox -e py312`→python, `./mvnw -q test`→jvm, `mvn package`→jvm, `dotnet test`→dotnet, `bazel build //...`→bazel, `cmake --build build -j8`→cmake.
- [ ] Step 2: Add to `TestClassifyLightCommands`: `cargo run`, `cargo fmt`, `cargo --version`, `go run .`, `go vet ./...`, `go version`, `docker compose up --build`, `docker ps`, `docker run app`, `npm run dev`, `npm start`, `npm install`, `npm test -- --watch`, `npx jest --watch`, `npx jest --listTests`, `npx vitest watch`, `npx vitest --ui`, `vite`, `npx next dev`, `npx webpack serve`, `npx playwright show-report`, `pytest --collect-only`, `make test`, `npx tsc --noEmit`, `ng test`, `mvn --version`, `dotnet --info`, `bazel version`, `cmake -S . -B build`.
- [ ] Step 3: `go test ./internal/detect/` → FAIL on new cases.
- [ ] Step 4: Implement in `classifySegment`; package managers (`npm|pnpm|yarn|bun`, plus `uv run`) are recognized before `stripPrefixes` drops them, so a bare script name is only heavy after a package manager. Shared `longRunning(args)` check for watch/ui flags anywhere in args (including after `--`).
- [ ] Step 5: `go test ./...` → PASS. Commit.

### Task 2: Manual runs in the process list

**Files:** Modify `internal/detect/procs.go`; Test `internal/detect/procs_test.go`

**Interfaces:** Consumes `classifySegment`. Produces `commandWords(argv []string) []string` (argv → typed words: unwrap `node|bun|python*` + script path, using the package dir under `node_modules/` (`@playwright/test` → `playwright`) or the script's base name; `python -m X` → `X`; Maven's `org.codehaus.plexus.classworlds.launcher.Launcher` → `mvn` + following args).

- [ ] Step 1: Test `TestRunningBuildsSeesOtherStacks`: ps sample with `cargo build`, `node /p/node_modules/.bin/../jest/bin/jest.js`, `node /p/node_modules/next/dist/bin/next build` under `node /opt/homebrew/bin/npm run build`, `/usr/bin/python3 -m pytest`, `java … org.codehaus.plexus.classworlds.launcher.Launcher test`, `docker build .`, plus light `node /p/node_modules/jest/bin/jest.js --watch`, `node /p/node_modules/next/dist/bin/next dev`, `/bin/zsh -c cargo build`. Want kinds in order: rust, js-test, script (npm, child next is nested), python, jvm, docker.
- [ ] Step 2: Run → FAIL.
- [ ] Step 3: In `buildOf`, after the xcodebuild/Gradle/swift paths, fall back to `classifySegment(commandWords(argv))` when argv[0]'s base is one of the known heads or interpreters (keeps ps cost low: only read `info` for candidate processes).
- [ ] Step 4: `go test ./...` → PASS (existing `TestRunningBuildsAreTopLevelHeavyProcesses` unchanged). Commit.

### Task 3: Words and release

**Files:** README.md, plugin/README.md, plugin/skills/chill/SKILL.md, plugin.json, plugin/plugin.json, plugin/.claude-plugin/plugin.json, gemini-extension.json, .claude-plugin/marketplace.json, plugin/hooks/*.json descriptions, cmd/chill/main.go help text, package comment in classify.go.

- [ ] Headline "Keep your computer cool while AI agents build."; list of supported tools; mobile/simulators stay a feature.
- [ ] `go vet ./... && go test ./...` PASS; live check on the Mac: hook waits for `cargo`/`npm run build`-like command while slots are full, `npm run dev` doesn't wait.
- [ ] Merge to main, `scripts/release.sh 0.4.0`, push, update installed plugins.
