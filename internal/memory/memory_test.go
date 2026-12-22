package memory

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

const mb = 1 << 20

const simUDID = "7518A1E0-1D37-44DC-9146-000000000001"

var procs = []detect.Proc{
	{PID: 100, PPID: 1, Args: "launchd_sim /Users/a/Library/Developer/CoreSimulator/Devices/" + simUDID + "/data/var/run/launchd_bootstrap.plist"},
	{PID: 101, PPID: 100, Args: "/Library/Developer/CoreSimulator/Volumes/iOS/SpringBoard.app/SpringBoard"},
	{PID: 200, PPID: 1, Args: "/Users/a/Library/Android/sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64-headless -avd Pixel_9 -no-window"},
	{PID: 300, PPID: 1, Args: "/jbr/bin/java -Xmx4096m -cp /Users/a/.gradle/wrapper/dists/gradle-8.11.1-bin/x/gradle-8.11.1/lib/gradle-daemon-main-8.11.1.jar org.gradle.launcher.daemon.bootstrap.GradleDaemon 8.11.1"},
	{PID: 301, PPID: 300, Args: "/jbr/bin/java -cp kotlin.jar org.jetbrains.kotlin.daemon.KotlinCompileDaemon --daemon-runFilesPath /x"},
	{PID: 400, PPID: 1, Args: "/Applications/Claude.app/Contents/MacOS/Claude"},
	{PID: 401, PPID: 400, Args: "/Users/a/Library/Application Support/Claude/claude-code/2.1/claude.app/Contents/MacOS/claude --args-from-env"},
	{PID: 402, PPID: 401, Args: "node /x/some-mcp/server.js"},
	{PID: 403, PPID: 401, Args: "xcodebuild -scheme App build"},
	{PID: 404, PPID: 403, Args: "/Applications/Xcode.app/Contents/Developer/usr/bin/swift-frontend -c"},
	{PID: 500, PPID: 1, Args: "/Applications/Microsoft Teams.app/Contents/MacOS/MSTeams"},
	{PID: 501, PPID: 500, Args: "/Applications/Microsoft Teams.app/Contents/Frameworks/Helper.app/Contents/MacOS/Helper --type=renderer"},
	{PID: 600, PPID: 1, Args: "grep GradleDaemon notes.txt"},
}

func size(pid int) uint64 { return 10 * mb }

func TestFindHolders(t *testing.T) {
	idle := time.Date(2026, 12, 22, 4, 0, 0, 0, time.UTC)
	hs := Find(procs, Sources{
		Size:     size,
		Gradle:   func(pid int, args string) (bool, time.Time) { return pid == 300, idle },
		Emulator: func(pid int, avd string) string { return "emulator-5554" },
	})
	byKind := map[string]Holder{}
	for _, h := range hs {
		if _, dup := byKind[h.Kind]; dup {
			t.Errorf("two holders of kind %s", h.Kind)
		}
		byKind[h.Kind] = h
	}
	if h := byKind[Simulator]; h.Device != "ios:id="+simUDID || h.Bytes != 20*mb || len(h.PIDs) != 2 {
		t.Errorf("simulator = %+v", h)
	}
	if h := byKind[Emulator]; h.Device != "android:emulator-5554" || h.Name != "Pixel_9" {
		t.Errorf("emulator = %+v", h)
	}
	// The Kotlin daemon belongs to the Gradle daemon that started it.
	if h := byKind[Gradle]; h.Name != "8.11.1" || h.Bytes != 20*mb || !h.Idle || !h.IdleSince.Equal(idle) {
		t.Errorf("gradle = %+v", h)
	}
	if len(hs) != 3 {
		t.Errorf("%d holders, want 3: %+v", len(hs), hs)
	}
}

func TestTreeSizeCountsDescendants(t *testing.T) {
	if got := TreeSize(procs, 403, size); got != 20*mb {
		t.Errorf("TreeSize = %d", got/mb)
	}
}

func TestOthers(t *testing.T) {
	agents, apps := Others(procs, size, map[int]bool{100: true, 200: true, 300: true, 403: true})
	if agents.Count != 1 || agents.Bytes != 20*mb { // claude and its MCP server, not its build
		t.Errorf("agents = %+v", agents)
	}
	got := map[string]uint64{}
	for _, a := range apps {
		got[a.Name] = a.Bytes / mb
	}
	if got["Microsoft Teams"] != 20 || got["Claude"] != 10 {
		t.Errorf("apps = %v", got)
	}
}

func TestGradleState(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "daemon", "8.11.1")
	os.MkdirAll(dir, 0o755)
	args := "java -cp " + home + "/wrapper/dists/gradle-8.11.1-bin/x/lib/gradle-daemon-main-8.11.1.jar org.gradle.launcher.daemon.bootstrap.GradleDaemon 8.11.1"
	const pre = " [INFO] [org.gradle.launcher.daemon.server.DaemonRegistryUpdater] Marking the daemon as "
	log := filepath.Join(dir, "daemon-300.out.log")
	noise := ""
	for i := 0; i < 5000; i++ {
		noise += "2026-12-22T04:16:06.715+0500 [DEBUG] [org.gradle] thread 3845: received something quite long to fill the log\n"
	}
	cases := []struct {
		name, log string
		idle      bool
	}{
		{"idle", "2026-12-22T04:07:08.427+0500" + pre + "busy, address: x\n2026-12-22T04:16:06.713+0500" + pre + "idle, address: x\n", true},
		{"busy", "2026-12-22T04:07:08.427+0500" + pre + "idle, address: x\n2026-12-22T04:16:06.713+0500" + pre + "busy, address: x\n", false},
		{"busy long ago in a long log", "2026-12-22T04:16:06.713+0500" + pre + "busy, address: x\n" + noise, false},
		{"idle before a long log", "2026-12-22T04:16:06.713+0500" + pre + "idle, address: x\n" + noise, true},
		{"never said", noise, false},
	}
	for _, c := range cases {
		os.WriteFile(log, []byte(c.log), 0o600)
		idle, since := GradleState(300, args, "")
		if idle != c.idle {
			t.Errorf("%s: idle = %v", c.name, idle)
		}
		if want := time.Date(2026, 12, 21, 23, 16, 6, 713e6, time.UTC); idle && !since.Equal(want) {
			t.Errorf("%s: since = %v", c.name, since)
		}
	}
	// Without a log chill can't tell, so the daemon counts as busy.
	if idle, _ := GradleState(999, args, ""); idle {
		t.Error("a daemon without a log must not count as idle")
	}
}

// The emulator doesn't always leave a note with its port, but its arguments
// may have it.
func TestEmulatorSerialFromArguments(t *testing.T) {
	for args, want := range map[string]string{
		"-avd A -no-window -port 5580": "android:emulator-5580",
		"-ports 5582,5583 @A":          "android:emulator-5582",
		"-avd A":                       "",
	} {
		hs := Find([]detect.Proc{{PID: 2, PPID: 1, Args: "/sdk/qemu/qemu-system-aarch64 " + args}}, Sources{
			Size:     size,
			Emulator: func(int, string) string { return "" },
		})
		if len(hs) != 1 || hs[0].Device != want || hs[0].Name != "A" {
			t.Errorf("%s: %+v, want %q", args, hs, want)
		}
	}
}
