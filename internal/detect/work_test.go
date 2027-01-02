package detect

import (
	"testing"
	"time"
)

func TestWorkCountsWhatABuildRunsElsewhere(t *testing.T) {
	const sim = "launchd_sim /Users/a/Library/Developer/CoreSimulator/Devices/AAA/data/var/run/launchd_bootstrap.plist"
	procs := []Proc{
		{PID: 10, PPID: 1, Args: "xcodebuild test", CPU: 2 * time.Second},
		{PID: 11, PPID: 10, Args: "/x/SWBBuildService", CPU: 3 * time.Second},
		{PID: 20, PPID: 1, Args: sim, CPU: time.Second},
		{PID: 21, PPID: 20, Args: "/x/App.app/App", CPU: 40 * time.Second},
		{PID: 30, PPID: 1, Args: "launchd_sim /x/CoreSimulator/Devices/BBB/data", CPU: 500 * time.Second},
		{PID: 35, PPID: 1, Args: "launchd_sim /x/XCTestDevices/CCC/data", CPU: 7 * time.Second},
		{PID: 40, PPID: 1, Args: "java org.gradle.wrapper.GradleWrapperMain test", CPU: time.Second},
		{PID: 50, PPID: 1, Args: "java org.gradle.launcher.daemon.bootstrap.GradleDaemon 8.11", CPU: 60 * time.Second},
		{PID: 51, PPID: 50, Args: "java worker.org.gradle.process.internal.worker.GradleWorkerMain", CPU: 5 * time.Second},
		{PID: 60, PPID: 1, Args: "/sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64 -avd x", CPU: 90 * time.Second},
		{PID: 70, PPID: 1, Args: "docker build .", CPU: time.Second},
	}
	builds := []Build{
		{PID: 10, Kind: "ios", Label: "xcodebuild test", Tests: true, Devices: []string{"ios:id=AAA"}},
		{PID: 10, Kind: "ios", Label: "xcodebuild build"},
		{PID: 10, Kind: "ios", Label: "xcodebuild test", Tests: true}, // on an unknown device
		{PID: 40, Kind: "android", Label: "gradle test"},
		{PID: 40, Kind: "android", Label: "gradle connectedCheck", Devices: []string{"android:*"}},
		{PID: 70, Kind: "docker", Label: "docker build ."},
	}
	Measure(procs, builds)
	// The app in its simulator and its clones, but not another simulator.
	want := []time.Duration{53, 5, -1, 66, 156, -1}
	for i, w := range want {
		got := builds[i].Work
		if got.Known != (w >= 0) || got.Known && got.CPU != w*time.Second {
			t.Errorf("%s %v: work = %v (known %v), want %ds", builds[i].Label, builds[i].Devices, got.CPU, got.Known, w)
		}
	}
	before := builds[1].Work.Tree
	procs = append(procs, Proc{PID: 12, PPID: 11, Args: "swift-frontend"})
	Measure(procs, builds)
	if builds[1].Work.Tree == before {
		t.Error("a new compiler must change the tree")
	}
}
