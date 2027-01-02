// Command chill keeps a computer cool while several coding agents build at once:
// heavy builds wait for their turn, each simulator or emulator serves one build
// at a time, and the memory that tools hold after builds can be given back.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yerass11/chill/internal/queue"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

const usageText = `chill keeps your computer cool while AI agents build.

Heavy builds and test runs (xcodebuild, Gradle, cargo, go test, docker build,
npm run build, jest, pytest, ...) wait for their turn, and each simulator or
emulator serves one build at a time. Agents can't turn on more simulators and
emulators than the computer has memory for.

Usage:
  chill                        what holds memory, and how much can be given back
  chill tidy [--dry-run]       shut down simulators, emulators and Gradle
                               daemons that nothing uses
      --all                    also devices an agent used in the last 15 minutes
  chill stats [--json]         memory given back and builds that took turns
  chill status [--json]        what runs, what waits, and how many builds fit
  chill run [options] -- CMD   wait for a turn, then run CMD
      --label TEXT             name shown in chill status
      --device ID              a device CMD needs alone (repeatable), such as
                               "ios:name=iPhone 17" or "android:emulator-5554"
  chill wait N; CMD            for agents: wait for a turn with ticket N, then CMD
  chill hook                   for agent plugins: wait before a heavy command
  chill hook-done              for agent plugins: give the turn back after it
  chill version

Settings (environment variables):
  CHILL_MAX=N         allow N builds at once (default: from memory and heat)
  CHILL_MAX_WAIT=30m  the longest an agent's command waits before it runs anyway
  CHILL_MAX_DEVICES=N allow N simulators and emulators to be on at once
                      (default: one per 12 GB of memory, at least 2; 0: any number)
  CHILL_TIDY=1        when memory is short before an agent's build, stop Gradle
                      daemons that have been idle for 5 minutes
  CHILL_DISABLE=1     turn chill off
`

func main() {
	if len(os.Args) < 2 {
		os.Exit(cmdMemory())
	}
	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "wait":
		os.Exit(cmdWait(os.Args[2:]))
	case "hook":
		os.Exit(cmdHook(os.Stdin))
	case "hook-done":
		os.Exit(cmdHookDone(os.Stdin))
	case "status", "st":
		os.Exit(cmdStatus(os.Args[2:]))
	case "tidy":
		os.Exit(cmdTidy(os.Args[2:]))
	case "memory", "mem":
		os.Exit(cmdMemory())
	case "stats":
		os.Exit(cmdStats(os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Println("chill", version)
	case "help", "--help", "-h":
		fmt.Print(usageText)
	default:
		fmt.Fprintf(os.Stderr, "chill: unknown command %q\n\n%s", os.Args[1], usageText)
		os.Exit(2)
	}
}

// home is where chill keeps its state: CHILL_HOME, or ~/.chill.
func home() string {
	if h := os.Getenv("CHILL_HOME"); h != "" {
		return h
	}
	dir, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), "chill")
	}
	return filepath.Join(dir, ".chill")
}

func store() queue.Store { return queue.Store{Dir: filepath.Join(home(), "state")} }

func disabled() bool { return on("CHILL_DISABLE") }

func autoTidy() bool { return on("CHILL_TIDY") }

func on(name string) bool {
	v := strings.ToLower(os.Getenv(name))
	return v != "" && v != "0" && v != "false"
}

func maxOverride() int {
	n, _ := strconv.Atoi(os.Getenv("CHILL_MAX"))
	return n
}

// shellJoin turns argv back into one command line, quoting where needed.
func shellJoin(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if a != "" && !strings.ContainsAny(a, " \t\n'\"\\$`;&|<>()*?[]#~{}") {
			out[i] = a
			continue
		}
		out[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(out, " ")
}
