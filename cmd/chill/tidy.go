package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/aS4meone/chill/internal/queue"
)

// cmdTidy shuts down the simulators and emulators that no build is using.
// With dryRun it only says what it would shut down.
func cmdTidy(dryRun bool) int {
	verb := "Shut down"
	if dryRun {
		verb = "Would shut down"
	}
	l := &looker{}
	v, _ := l.look()
	s, _ := store().Load()
	queue.Prune(&s, time.Now(), v)
	busy := map[string]bool{}
	for _, b := range v.Builds {
		for _, d := range b.Devices {
			busy[d] = true
		}
	}
	for _, g := range s.Granted {
		for _, d := range g.Devices {
			busy[d] = true
		}
	}

	stopped := 0
	if runtime.GOOS == "darwin" {
		for _, sim := range listSimulators(true) {
			if busy["ios:id="+sim.UDID] {
				fmt.Printf("Keeping %s: a build uses it\n", sim.Name)
				continue
			}
			if !dryRun {
				if err := exec.Command("xcrun", "simctl", "shutdown", sim.UDID).Run(); err != nil {
					fmt.Fprintf(os.Stderr, "Couldn't shut down %s: %v\n", sim.Name, err)
					continue
				}
			}
			fmt.Printf("%s %s\n", verb, sim.Name)
			stopped++
		}
	}
	if adb := findADB(); adb != "" && !busy["android:*"] {
		out, _ := exec.Command(adb, "devices").Output()
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) < 2 || !strings.HasPrefix(f[0], "emulator-") || f[1] != "device" {
				continue
			}
			if busy["android:"+f[0]] {
				fmt.Printf("Keeping %s: a build uses it\n", f[0])
				continue
			}
			if !dryRun {
				if err := exec.Command(adb, "-s", f[0], "emu", "kill").Run(); err != nil {
					fmt.Fprintf(os.Stderr, "Couldn't shut down %s: %v\n", f[0], err)
					continue
				}
			}
			fmt.Printf("%s %s\n", verb, f[0])
			stopped++
		}
	}
	if stopped == 0 {
		fmt.Println("Nothing to shut down.")
	}
	return 0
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
