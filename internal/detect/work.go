package detect

import (
	"slices"
	"strings"
	"time"
)

// Work is how much a running build has done so far. Two looks at it tell a
// build that works from one that is stuck.
type Work struct {
	CPU   time.Duration // processor time of everything that works for the build
	Tree  uint64        // changes when the build starts or ends a process
	Known bool          // false when the work happens where chill can't see it
}

// Measure fills in the Work of builds that run among procs. Much of it happens
// outside the build's own processes: tests run in a simulator or an emulator,
// Gradle builds in its daemon.
func Measure(procs []Proc, builds []Build) {
	children := map[int][]int{}
	byPID := map[int]Proc{}
	for _, p := range procs {
		children[p.PPID] = append(children[p.PPID], p.PID)
		byPID[p.PID] = p
	}
	// tree adds up a process and everything under it.
	tree := func(root int) (cpu time.Duration, shape uint64) {
		for queue, seen := []int{root}, map[int]bool{}; len(queue) > 0; {
			pid := queue[0]
			queue = queue[1:]
			if seen[pid] {
				continue
			}
			seen[pid] = true
			cpu += byPID[pid].CPU
			shape = shape*31 + uint64(pid)
			kids := children[pid]
			slices.Sort(kids)
			queue = append(queue, kids...)
		}
		return cpu, shape
	}
	elsewhere := func(match func(args string) bool) (cpu time.Duration) {
		for _, p := range procs {
			if match(p.Args) {
				c, _ := tree(p.PID)
				cpu += c
			}
		}
		return cpu
	}
	for i := range builds {
		b := &builds[i]
		b.Work = Work{}
		if !visible(*b) {
			continue
		}
		cpu, shape := tree(b.PID)
		if b.Kind == "ios" && len(b.Devices) > 0 {
			cpu += elsewhere(func(args string) bool { return simulates(args, b.Devices) })
		}
		if b.Kind == "android" {
			cpu += elsewhere(func(args string) bool {
				return strings.Contains(args, "org.gradle.launcher.daemon.bootstrap.GradleDaemon") ||
					strings.Contains(args, "org.jetbrains.kotlin.daemon.KotlinCompileDaemon") ||
					len(b.Devices) > 0 && strings.Contains(args, "/qemu-system-")
			})
		}
		b.Work = Work{CPU: cpu, Tree: shape, Known: true}
	}
}

// visible reports whether chill can see where a build works. Docker, Bazel and
// .NET work in servers of their own, and macOS starts the tests of a Mac app
// outside xcodebuild.
func visible(b Build) bool {
	switch b.Kind {
	case "docker", "bazel", "dotnet":
		return false
	case "ios":
		return !b.Tests || len(b.Devices) > 0
	}
	return true
}

// simulates reports whether a process is the root of one of these simulators,
// or of a copy Xcode makes of them to run tests in parallel.
func simulates(args string, devices []string) bool {
	if first, _, _ := strings.Cut(args, " "); !strings.HasSuffix(first, "launchd_sim") {
		return false
	}
	if strings.Contains(args, "/XCTestDevices/") {
		return true
	}
	return slices.ContainsFunc(devices, func(d string) bool {
		udid, ok := strings.CutPrefix(d, "ios:id=")
		return ok && strings.Contains(args, udid)
	})
}
