package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"
)

const (
	simA = "3CFF3FDA-E0AD-4327-9140-D6666590925B"
	simB = "45FEE83D-59C5-4F35-9A56-B3338694493F"
	simC = "10CFC0F1-5E4E-44EB-AE80-A8B578327E57"
)

// bench is a computer with simulators A, B and C, where tests choose what runs.
type bench struct {
	t              *testing.T
	bin, home, dir string
	env            []string
}

func newBench(t *testing.T) *bench {
	t.Helper()
	if testing.Short() {
		t.Skip("builds the binary")
	}
	b := &bench{t: t, bin: buildChill(t), home: t.TempDir(), dir: t.TempDir()}
	// Instead of this computer's own simulators.
	tools := t.TempDir()
	list := fmt.Sprintf(`{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-27-0":[
{"name":"iPhone A","udid":"%s","state":"Shutdown","isAvailable":true},
{"name":"iPhone B","udid":"%s","state":"Shutdown","isAvailable":true},
{"name":"iPad C","udid":"%s","state":"Shutdown","isAvailable":true}]}}`, simA, simB, simC)
	os.WriteFile(filepath.Join(tools, "xcrun"), []byte("#!/bin/sh\ncat <<'EOF'\n"+list+"\nEOF\n"), 0o755)
	b.env = []string{"PATH=" + tools + ":" + os.Getenv("PATH"), "CHILL_MAX=4", "CHILL_MAX_DEVICES=2"}
	return b
}

// running sets the simulators and emulators in the process list.
func (b *bench) running(devices ...string) {
	var ps strings.Builder
	for i, d := range devices {
		if len(d) == 36 {
			fmt.Fprintf(&ps, "%d 1 launchd_sim /Users/u/Library/Developer/CoreSimulator/Devices/%s/data/var/run/launchd_bootstrap.plist\n", 900001+i, d)
		} else {
			fmt.Fprintf(&ps, "%d 1 /sdk/emulator/qemu/darwin-aarch64/qemu-system-aarch64 -avd %s -port %d\n", 900001+i, d, 5554+2*i)
		}
	}
	os.WriteFile(os.Getenv("CHILL_TEST_PS"), []byte(ps.String()), 0o600)
}

// hook runs the hook for a tool call and returns what it prints and its exit code.
func (b *bench) hook(session, tool string, input map[string]any, args ...string) (string, int) {
	b.t.Helper()
	in := map[string]any{"session_id": session, "cwd": b.dir, "tool_name": tool, "tool_input": input, "hook_event_name": "PreToolUse"}
	if session != "" {
		in["transcript_path"] = "/u/.claude/projects/p/" + session + ".jsonl"
	}
	if len(args) == 0 {
		args = []string{"hook"}
	} else {
		in["hook_event_name"] = "PostToolUse"
	}
	j, _ := json.Marshal(in)
	c := exec.Command(b.bin, args...)
	c.Env = append(append(os.Environ(), "CHILL_HOME="+b.home), b.env...)
	c.Stdin = bytes.NewReader(j)
	out, err := c.CombinedOutput()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		b.t.Fatal(err)
	}
	return string(out), c.ProcessState.ExitCode()
}

func (b *bench) bash(session, command string) (string, int) {
	b.t.Helper()
	return b.hook(session, "Bash", map[string]any{"command": command})
}

func refused(out string) bool { return strings.Contains(out, `"permissionDecision":"deny"`) }

func TestHookRefusesAThirdSimulator(t *testing.T) {
	b := newBench(t)
	nameA, nameB := "iPhone A", "iPhone B"
	if runtime.GOOS != "darwin" { // simctl tells the names
		nameA, nameB = simA, simB
	}
	b.running(simA)
	if out, _ := b.bash("one", "xcrun simctl boot "+simB); out != "" {
		t.Errorf("the second was refused:\n%s", out)
	}
	b.running(simA, simB)
	b.bash("one", "xcrun simctl launch "+simB+" com.app")
	out, code := b.bash("two", "xcrun simctl boot "+simC)
	if !refused(out) || code != 0 {
		t.Fatalf("the third wasn't refused: %d\n%s", code, out)
	}
	for _, want := range []string{nameA + ", ", "nothing has used it lately", "xcrun simctl shutdown " + simA, nameB + ", ", "an agent used it"} {
		if !strings.Contains(out, want) {
			t.Errorf("the answer doesn't say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "xcrun simctl shutdown "+simB) {
		t.Errorf("it offers to turn off another chat's simulator:\n%s", out)
	}
	if out, _ := b.bash("one", "xcrun simctl boot "+simC); !strings.Contains(out, "yours. To turn it off: xcrun simctl shutdown "+simB) {
		t.Errorf("a chat may turn off its own:\n%s", out)
	}
	for _, command := range []string{
		"xcrun simctl boot " + simA,
		"xcrun simctl shutdown " + simA + "; xcrun simctl boot " + simC,
		"xcrun simctl list devices",
		"xcodebuild build -scheme App -destination id=" + simC,
	} {
		b.home = t.TempDir()
		if out, _ := b.bash("two", command); out != "" {
			t.Errorf("%s: %s", command, out)
		}
	}
	for _, command := range []string{
		"emulator -avd pixel &",
		"xcodebuild test -scheme App -destination 'platform=iOS Simulator,id=" + simC + "'",
		"for n in 1 2; do xcrun simctl boot $(cat sim$n); done",
	} {
		b.home = t.TempDir()
		if out, _ := b.bash("two", command); !refused(out) {
			t.Errorf("%s wasn't refused", command)
		}
	}
	b.running()
	if out, _ := b.bash("two", "for n in 1 2 3; do xcrun simctl boot $(cat sim$n); done"); !refused(out) || !strings.Contains(out, "None is on now: turn on 2 at most.") || strings.Contains(out, "Use one of yours") {
		t.Errorf("three at once: %s", out)
	}
	b.env = append(b.env, "CHILL_MAX_DEVICES=1")
	b.running(simA)
	if out, _ := b.bash("two", "xcrun simctl boot "+simB); !strings.Contains(out, "more than 1 simulator or emulator would be on") {
		t.Errorf("a limit of one: %s", out)
	}
	b.env = append(b.env, "CHILL_MAX_DEVICES=0")
	if out, _ := b.bash("two", "xcrun simctl boot "+simC); out != "" {
		t.Errorf("refused without a limit:\n%s", out)
	}
}

func TestHookKnowsSimulatorsByName(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("simulators have names on a Mac only")
	}
	b := newBench(t)
	b.running(simA, simB)
	if out, _ := b.bash("one", `xcodebuild test -scheme App -destination "platform=iOS Simulator,name=iPhone A"`); out != "" {
		t.Errorf("tests on a simulator that is on:\n%s", out)
	}
	if out, _ := b.bash("one", `xcrun simctl boot "iPad C"`); !refused(out) {
		t.Errorf("a third one by its name: %q", out)
	}
	// Not a simulator: a phone on a cable.
	if out, _ := b.bash("one", "xcodebuild test -scheme App -destination id=00008140-0011223344"); out != "" {
		t.Errorf("tests on a real phone:\n%s", out)
	}
}

func TestPanelIsUnderTheLimit(t *testing.T) {
	const tool = "mcp__Claude_Code_iOS_Simulator__control"
	b := newBench(t)
	b.running(simA, simB)
	if out, _ := b.hook("one", tool, map[string]any{"action": "attach", "device": simC}); !refused(out) {
		t.Errorf("attach turned on a third one: %q", out)
	}
	if out, _ := b.hook("one", tool, map[string]any{"action": "launch", "udid": simC, "app_path": "/a.app"}); !refused(out) {
		t.Errorf("launch turned on a third one: %q", out)
	}
	for _, input := range []map[string]any{
		{"action": "attach"}, {"action": "attach", "device": simA}, {"action": "tap", "device": simB, "x": 1, "y": 2}, {"action": "screenshot"},
	} {
		if out, _ := b.hook("one", tool, input); out != "" {
			t.Errorf("%v: %s", input, out)
		}
	}
	s, err := queue.Store{Dir: filepath.Join(b.home, "state")}.Load()
	if err != nil || s.Users["ios:id="+simB].Session != "one" {
		t.Errorf("who uses the simulator isn't noted: %+v, %v", s.Users, err)
	}
	b.running("pixel", "tablet")
	if out, _ := b.hook("one", tool, map[string]any{"action": "attach"}); !refused(out) {
		t.Errorf("attach turns one on when no simulator is: %q", out)
	}
}

// The other agents read a refusal from stderr, with exit code 2.
func TestRefusalForOtherAgents(t *testing.T) {
	b := newBench(t)
	b.running(simA, simB)
	command := map[string]any{"command": "xcrun simctl boot " + simC}
	for _, tool := range []string{"Bash", "run_shell_command"} {
		if out, code := b.hook("", tool, command); code != 2 || !strings.HasPrefix(out, "chill: this was not run") {
			t.Errorf("%s: %d %q", tool, code, out)
		}
	}
	if out, code := b.hook("", "run_command", map[string]any{"CommandLine": "xcrun simctl boot " + simC}); code != 0 || out != "" {
		t.Errorf("Antigravity: %d %q", code, out)
	}
}

// A script may turn on a device chill can't name, so the chat hears about it
// afterwards.
func TestDoneTellsWhenTooManyAreOn(t *testing.T) {
	b := newBench(t)
	os.WriteFile(filepath.Join(b.dir, "up.sh"), []byte("U=$(pick)\nxcrun simctl boot $U\n"), 0o600)
	command := map[string]any{"command": "bash up.sh"}
	b.running(simA, simB)
	if out, _ := b.hook("one", "Bash", command); out != "" {
		t.Errorf("before: %s", out)
	}
	b.running(simA, simB, simC)
	out, _ := b.hook("one", "Bash", command, "hook-done")
	if !strings.Contains(out, `"hookEventName":"PostToolUse"`) || !strings.Contains(out, "3 simulators and emulators are on") {
		t.Errorf("after: %q", out)
	}
	if out, _ := b.hook("one", "Bash", map[string]any{"command": "ls"}, "hook-done"); out != "" {
		t.Errorf("after something else: %s", out)
	}
}

func TestGrown(t *testing.T) {
	now := time.Now()
	hs := []memory.Holder{
		{Kind: memory.Emulator, Name: "pixel", Device: "android:emulator-5554", Bytes: 8 << 30},
		{Kind: memory.Simulator, Name: simA, Device: "ios:id=" + simA, Bytes: 13 << 30},
		{Kind: memory.Simulator, Name: simB, Device: "ios:id=" + simB, Bytes: 2 << 30},
	}
	l := &looker{loaded: true, sims: []simulator{{Name: "iPhone A", UDID: simA}, {Name: "iPhone B", UDID: simB}}}
	var s queue.State
	queue.Use(&s, []string{"ios:id=" + simA, "ios:id=" + simB, "android:emulator-5554"}, queue.User{Session: "one"}, now)
	if got := l.grown(call{Session: "two"}, &s, hs, now); got != "" {
		t.Errorf("another chat heard: %s", got)
	}
	got := l.grown(call{Session: "one"}, &s, hs, now)
	if !strings.Contains(got, "iPhone A holds 13.0 GB") || !strings.Contains(got, "xcrun simctl shutdown "+simA+"; xcrun simctl boot "+simA) {
		t.Errorf("grown = %q", got)
	}
	if got := l.grown(call{Session: "one"}, &s, hs, now.Add(time.Minute)); got != "" {
		t.Errorf("told again a minute later: %s", got)
	}
	if got := l.grown(call{Session: "one"}, &s, hs, now.Add(time.Hour)); got == "" {
		t.Error("not told again an hour later")
	}
}

func TestStatusCountsDevices(t *testing.T) {
	b := newBench(t)
	if out := chill(t, b.bin, b.home, "", b.env, "status"); strings.Contains(out, "simulator") {
		t.Errorf("none is on:\n%s", out)
	}
	b.running(simA, "pixel")
	if out := chill(t, b.bin, b.home, "", b.env, "status"); !strings.Contains(out, "2 simulators and emulators are on, 2 at most") {
		t.Errorf("two are on:\n%s", out)
	}
}
