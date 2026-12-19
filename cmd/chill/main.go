// Command chill keeps a computer cool while several coding agents build iOS and
// Android apps at once: heavy builds wait for their turn, and each simulator or
// emulator serves one build at a time.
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
emulator serves one build at a time.

Usage:
  chill status [--json]        what runs, what waits, and how many builds fit
  chill run [options] -- CMD   wait for a turn, then run CMD
      --label TEXT             name shown in chill status
      --device ID              a device CMD needs alone (repeatable), such as
                               "ios:name=iPhone 17" or "android:emulator-5554"
  chill tidy [--dry-run]       shut down simulators and emulators no build uses
  chill hook                   for agent plugins: wait before a heavy command
  chill hook-done              for agent plugins: give the turn back after it
  chill version

Settings (environment variables):
  CHILL_MAX=N         allow N builds at once (default: from memory and heat)
  CHILL_MAX_WAIT=30m  the longest an agent's command waits before it runs anyway
  CHILL_DISABLE=1     turn chill off
`

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usageText)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "hook":
		os.Exit(cmdHook(os.Stdin))
	case "hook-done":
		os.Exit(cmdHookDone(os.Stdin))
	case "status", "st":
		os.Exit(cmdStatus(os.Args[2:]))
	case "tidy":
		os.Exit(cmdTidy(len(os.Args) > 2 && os.Args[2] == "--dry-run"))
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

func disabled() bool {
	v := strings.ToLower(os.Getenv("CHILL_DISABLE"))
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
