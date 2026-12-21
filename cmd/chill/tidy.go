package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"
	"github.com/yerass11/chill/internal/system"
)

// cmdTidy shuts down the simulators, emulators and Gradle daemons that nothing
// uses, and says how much memory that gave back.
func cmdTidy(args []string) int {
	dryRun, all := false, false
	for _, a := range args {
		switch a {
		case "--dry-run":
			dryRun = true
		case "--all":
			all = true
		default:
			fmt.Fprintf(os.Stderr, "chill tidy: unknown option %q\nUsage: chill tidy [--dry-run] [--all]\n", a)
			return 2
		}
	}
	l := &looker{}
	v, _ := l.look()
	s, _ := store().Load()
	now := time.Now()
	queue.Prune(&s, now, v)

	var freed uint64
	stopped := 0
	hs := l.holders()
	for _, h := range hs {
		name := h.Kind + " " + l.holderName(h)
		if why := inUse(h, hs, &s, v, all, now); why != "" {
			fmt.Printf("Keeping %s: %s\n", name, why)
			continue
		}
		if dryRun {
			fmt.Printf("Would shut down %s (%s)\n", name, size(h.Bytes))
		} else {
			if err := shutDown(h); err != nil {
				fmt.Fprintf(os.Stderr, "Couldn't shut down %s: %v\n", name, err)
				continue
			}
			fmt.Printf("Shut down %s (%s)\n", name, size(h.Bytes))
		}
		freed += h.Bytes
		stopped++
	}
	switch {
	case stopped == 0:
		fmt.Println("Nothing to shut down.")
	case dryRun:
		fmt.Printf("\nThat would give back %s. chill can't see what you use by hand: check the list first.\n", size(freed))
	default:
		addStats(func(t *totals) { t.Cleanups++; t.FreedBytes += freed })
		fmt.Printf("\nGave back %s.\n", size(freed))
	}
	return 0
}

// tidyGradle stops the Gradle daemons that have been idle for a while. It runs
// on its own only with CHILL_TIDY=1. Simulators and emulators are never shut
// down on their own: chill can't know that nobody is looking at them.
func (l *looker) tidyGradle(s *queue.State, v queue.View) {
	now := time.Now()
	hs := l.holders()
	for _, h := range hs {
		if h.Kind != memory.Gradle || now.Sub(h.IdleSince) < 5*time.Minute || inUse(h, hs, s, v, false, now) != "" {
			continue
		}
		if shutDown(h) == nil {
			addStats(func(t *totals) { t.Cleanups++; t.FreedBytes += h.Bytes })
		}
	}
}

// shutDown ends a holder the way its own tools do, and returns once it's gone.
func shutDown(h memory.Holder) error {
	switch h.Kind {
	case memory.Simulator:
		if err := exec.Command("xcrun", "simctl", "shutdown", strings.TrimPrefix(h.Device, "ios:id=")).Run(); err != nil {
			return err
		}
	case memory.Emulator:
		adb := findADB()
		if adb == "" {
			return fmt.Errorf("can't find adb")
		}
		if err := exec.Command(adb, "-s", strings.TrimPrefix(h.Device, "android:"), "emu", "kill").Run(); err != nil {
			return err
		}
	case memory.Gradle:
		// Look again right before: a build may have started, or the process
		// number may belong to something else by now.
		argv, env := system.Info(h.Root)
		if strings.Join(argv, " ") != h.Args {
			return fmt.Errorf("it's gone or has changed")
		}
		if idle, _ := memory.GradleState(h.Root, h.Args, env["GRADLE_USER_HOME"]); !idle {
			return fmt.Errorf("it started building")
		}
		if err := syscall.Kill(h.Root, syscall.SIGTERM); err != nil {
			return err
		}
		// Its Kotlin compiler and workers have nothing to do without it.
		for _, pid := range h.PIDs[1:] {
			argv, _ := system.Info(pid)
			if a := strings.Join(argv, " "); strings.Contains(a, "KotlinCompileDaemon") || strings.Contains(a, "GradleWorkerMain") {
				_ = syscall.Kill(pid, syscall.SIGTERM)
			}
		}
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if gone(h.Root) {
			return nil
		}
	}
	return fmt.Errorf("it didn't stop")
}

func gone(pid int) bool {
	if !system.Alive(pid) {
		return true
	}
	_, zombies, err := system.Procs()
	return err == nil && zombies[pid]
}

// findADB looks for adb on the PATH and in the usual Android SDK places.
func findADB() string {
	if p, err := exec.LookPath("adb"); err == nil {
		return p
	}
	homeDir, _ := os.UserHomeDir()
	for _, sdk := range []string{
		os.Getenv("ANDROID_HOME"),
		os.Getenv("ANDROID_SDK_ROOT"),
		filepath.Join(homeDir, "Library", "Android", "sdk"),
		filepath.Join(homeDir, "Android", "Sdk"),
	} {
		if sdk == "" {
			continue
		}
		p := filepath.Join(sdk, "platform-tools", "adb")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}
