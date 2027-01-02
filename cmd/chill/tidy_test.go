package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"

	"github.com/yerass11/chill/internal/detect"
)

// The test binary can stand in for a Gradle daemon: it just stays alive.
func TestMain(m *testing.M) {
	if os.Getenv("CHILL_FAKE_DAEMON") != "" {
		time.Sleep(time.Minute)
		os.Exit(0)
	}
	code := m.Run()
	if !testing.Short() {
		if bin, _ := built(); bin != "" {
			os.RemoveAll(filepath.Dir(bin))
		}
	}
	os.Exit(code)
}

type fakeGradle struct {
	cmd  *exec.Cmd
	log  string
	done chan struct{}
}

// startFakeGradle runs a process that looks like a Gradle daemon, and makes
// chill see only that process: never the real tools on this computer.
func startFakeGradle(t *testing.T, state string, ago time.Duration) *fakeGradle {
	t.Helper()
	gradleHome := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"/jdk/bin/java", "-Xmx4096m", "org.gradle.launcher.daemon.bootstrap.GradleDaemon", "8.11.1"}
	c := &exec.Cmd{Path: self, Args: args, Env: append(os.Environ(), "CHILL_FAKE_DAEMON=1", "GRADLE_USER_HOME="+gradleHome)}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	g := &fakeGradle{cmd: c, done: make(chan struct{})}
	go func() { c.Wait(); close(g.done) }()
	t.Cleanup(func() { c.Process.Kill(); <-g.done })
	dir := filepath.Join(gradleHome, "daemon", "8.11.1")
	os.MkdirAll(dir, 0o755)
	g.log = filepath.Join(dir, fmt.Sprintf("daemon-%d.out.log", c.Process.Pid))
	os.WriteFile(g.log, []byte(time.Now().Add(-ago).Format("2006-01-02T15:04:05.000-0700")+" [INFO] [x] Marking the daemon as "+state+", address: y\n"), 0o600)
	ps := filepath.Join(t.TempDir(), "ps.txt")
	os.WriteFile(ps, []byte(fmt.Sprintf("%d 1 %s\n", c.Process.Pid, strings.Join(args, " "))), 0o600)
	t.Setenv("CHILL_TEST_PS", ps)
	return g
}

func (g *fakeGradle) stopped() bool {
	select {
	case <-g.done:
		return true
	case <-time.After(300 * time.Millisecond):
		return false
	}
}

func chill(t *testing.T, bin, home, stdin string, env []string, args ...string) string {
	t.Helper()
	c := exec.Command(bin, args...)
	c.Env = append(append(os.Environ(), "CHILL_HOME="+home), env...)
	c.Stdin = strings.NewReader(stdin)
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("chill %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestTidyStopsOnlyIdleGradleDaemons(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()

	busy := startFakeGradle(t, "busy", time.Hour)
	if out := chill(t, bin, home, "", nil, "tidy", "--all"); !strings.Contains(out, "Keeping Gradle daemon 8.11.1: it is building") || busy.stopped() {
		t.Errorf("a building daemon must stay:\n%s", out)
	}
	fresh := startFakeGradle(t, "idle", 5*time.Second)
	if out := chill(t, bin, home, "", nil, "tidy"); !strings.Contains(out, "Keeping") || fresh.stopped() {
		t.Errorf("a daemon that just finished must stay:\n%s", out)
	}
	idle := startFakeGradle(t, "idle", 10*time.Minute)
	if out := chill(t, bin, home, "", nil); !strings.Contains(out, "idle for 10m") || !strings.Contains(out, "chill tidy gives back up to") {
		t.Errorf("chill:\n%s", out)
	}
	if out := chill(t, bin, home, "", nil, "tidy", "--dry-run"); !strings.Contains(out, "Would shut down Gradle daemon 8.11.1") || idle.stopped() {
		t.Errorf("--dry-run must not stop anything:\n%s", out)
	}
	if out := chill(t, bin, home, "", nil, "tidy"); !strings.Contains(out, "Shut down Gradle daemon 8.11.1") || !idle.stopped() {
		t.Errorf("an idle daemon should stop:\n%s", out)
	}
	var got totals
	if err := json.Unmarshal([]byte(chill(t, bin, home, "", nil, "stats", "--json")), &got); err != nil || got.Cleanups != 1 || got.FreedBytes == 0 {
		t.Errorf("stats = %+v, %v", got, err)
	}
}

// Nothing is stopped on its own unless the user asked for it.
func TestHookLeavesIdleDaemonsAloneByDefault(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	g := startFakeGradle(t, "idle", time.Hour)
	chill(t, bin, t.TempDir(), `{"tool_name":"Bash","tool_input":{"command":"docker build ."}}`, nil, "hook")
	if g.stopped() {
		t.Error("the hook stopped a daemon without CHILL_TIDY")
	}
}

func TestStatsCountBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()
	roomy := []string{"CHILL_MAX=4"} // whatever this computer's heat and memory
	// A computer that used chill before 0.5 has a history of waits only.
	os.WriteFile(filepath.Join(home, "history.jsonl"), []byte(`{"at":"2026-12-18T18:00:49+05:00","label":"swift build","waited_s":120,"via":"agent"}`+"\n"), 0o600)
	chill(t, bin, home, `{"tool_name":"Bash","tool_input":{"command":"swift build"}}`, roomy, "hook")
	chill(t, bin, home, "", roomy, "run", "--", "true")
	var got totals
	json.Unmarshal([]byte(chill(t, bin, home, "", nil, "stats", "--json")), &got)
	if got.Builds != 3 || got.Waited != 1 || got.LongestWait != 120 || got.Since.Year() != 2026 {
		t.Errorf("stats = %+v", got)
	}
}

func TestInUse(t *testing.T) {
	now := time.Now()
	sim := memory.Holder{Kind: memory.Simulator, Device: "ios:id=A"}
	emu := memory.Holder{Kind: memory.Emulator, Device: "android:emulator-5554"}
	idle := memory.Holder{Kind: memory.Gradle, Idle: true, IdleSince: now.Add(-time.Hour)}
	touched := queue.State{Notes: queue.Notes{Touched: map[string]time.Time{"ios:id=A": now.Add(-5 * time.Minute), "android:*": now.Add(-time.Hour)}}}
	building := func(b detect.Build) queue.View { return queue.View{Builds: []detect.Build{b}} }
	cases := []struct {
		name string
		h    memory.Holder
		s    queue.State
		v    queue.View
		all  bool
		keep bool
	}{
		{"unused simulator", sim, queue.State{}, queue.View{}, false, false},
		{"a build uses it, even with --all", sim, queue.State{}, building(detect.Build{Devices: []string{"ios:id=A"}}), true, true},
		{"an agent used it", sim, touched, queue.View{}, false, true},
		{"an agent used it, --all", sim, touched, queue.View{}, true, false},
		{"used an hour ago", emu, touched, queue.View{}, false, false},
		{"a build uses all Android devices", emu, queue.State{}, building(detect.Build{Devices: []string{"android:*"}}), true, true},
		{"emulator without a serial", memory.Holder{Kind: memory.Emulator}, queue.State{}, queue.View{}, true, true},
		{"idle Gradle", idle, queue.State{}, queue.View{}, false, false},
		{"a Gradle build got its turn", idle, queue.State{Granted: []queue.Entry{{Label: "gradlew test"}}}, queue.View{}, true, true},
	}
	for _, c := range cases {
		if why := inUse(c.h, []memory.Holder{c.h}, &c.s, c.v, c.all, now); (why != "") != c.keep {
			t.Errorf("%s: inUse = %q", c.name, why)
		}
	}
	other := memory.Holder{Kind: memory.Gradle}
	if why := inUse(idle, []memory.Holder{idle, other}, &queue.State{}, queue.View{}, true, now); why == "" {
		t.Error("an idle daemon must stay while another one builds: they may share a Kotlin daemon")
	}
}

func TestHookNotesTheDevicesAnAgentUses(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()
	chill(t, bin, home, `{"tool_name":"Bash","tool_input":{"command":"adb -s emulator-5554 shell input tap 1 2"}}`, nil, "hook")
	s, err := queue.Store{Dir: filepath.Join(home, "state")}.Load()
	if _, ok := queue.LastTouch(&s, "android:emulator-5554"); err != nil || !ok {
		t.Errorf("state = %+v, %v", s, err)
	}
}

// CHILL_TIDY=1: only a daemon that has rested for a while is stopped.
func TestTidyGradleOnItsOwn(t *testing.T) {
	t.Setenv("CHILL_HOME", t.TempDir())
	for _, c := range []struct {
		state string
		ago   time.Duration
		stops bool
	}{{"idle", 2 * time.Minute, false}, {"busy", time.Hour, false}, {"idle", 6 * time.Minute, true}} {
		g := startFakeGradle(t, c.state, c.ago)
		l := &looker{}
		v, _ := l.look()
		l.tidyGradle(&queue.State{}, v)
		if g.stopped() != c.stops {
			t.Errorf("%s for %v: stopped = %v", c.state, c.ago, !c.stops)
		}
	}
	if got := loadStats(); got.Cleanups != 1 {
		t.Errorf("stats = %+v", got)
	}
}
