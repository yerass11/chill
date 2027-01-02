package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A busy computer: chill run holds the only place for a while.
type busy struct {
	t              *testing.T
	bin, home, log string
}

func newBusy(t *testing.T, seconds string) *busy {
	t.Helper()
	if testing.Short() {
		t.Skip("builds the binary")
	}
	b := &busy{t: t, bin: buildChill(t), home: t.TempDir()}
	dir := filepath.Join(t.TempDir(), "projects", "x")
	os.MkdirAll(dir, 0o755)
	b.log = filepath.Join(dir, "chat.jsonl")
	os.WriteFile(b.log, []byte(`{"type":"user","message":"hi"}
{"type":"ai-title","aiTitle":"Older title","sessionId":"1"}
{"type":"ai-title","aiTitle":"Cart screen","sessionId":"1"}
{"type":"user","message":"bye"}
`), 0o600)
	started := filepath.Join(t.TempDir(), "started")
	c := exec.Command(b.bin, "run", "--label", "big build", "--", "sh", "-c", "touch "+started+"; exec sleep "+seconds)
	c.Env = b.env()
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Process.Kill(); c.Wait() })
	go c.Wait()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			return b
		}
		if time.Now().After(deadline) {
			t.Fatal("the big build never started")
		}
	}
}

func (b *busy) env(more ...string) []string {
	return append(append(os.Environ(), "CHILL_HOME="+b.home, "CHILL_MAX=1", "CHILL_MAX_WAIT=20s", "CHILL_TEST_PATIENCE=1s"), more...)
}

// hook passes a Bash call of Claude Code to chill and returns what it prints
// and how long it took.
func (b *busy) hook(step, command string, background bool, more ...string) (string, time.Duration) {
	b.t.Helper()
	in, _ := json.Marshal(map[string]any{"tool_name": "Bash", "hook_event_name": "PreToolUse", "transcript_path": b.log, "cwd": b.t.TempDir(),
		"tool_input": map[string]any{"command": command, "run_in_background": background}})
	c := exec.Command(b.bin, step)
	c.Env = b.env(more...)
	c.Stdin = strings.NewReader(string(in))
	start := time.Now()
	out, err := c.Output()
	if err != nil {
		b.t.Fatalf("chill %s: %v", step, err)
	}
	return string(out), time.Since(start)
}

func TestABackgroundCommandWaitsByItself(t *testing.T) {
	b := newBusy(t, "6")
	out, took := b.hook("hook", "./gradlew test", true)
	if !strings.Contains(out, `"permissionDecision":"deny"`) || !strings.Contains(out, "big build") {
		t.Fatalf("the agent wasn't asked to start it again: %q", out)
	}
	if took > 4*time.Second {
		t.Errorf("the agent was kept for %v", took)
	}
	m := regexp.MustCompile(`chill wait (\d+); `).FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no ticket: %q", out)
	}
	command := "chill wait " + m[1] + "; ./gradlew test"
	for _, step := range []string{"hook", "hook-done"} {
		if out, took := b.hook(step, command, true); out != "" || took > time.Second {
			t.Errorf("%s of the same command with its ticket: %q after %v", step, out, took)
		}
	}
	// What the agent's shell then runs: it must start after the big build.
	sh := exec.Command("sh", "-c", b.bin+" wait "+m[1]+"; echo runs; "+b.bin+" status --json; true")
	sh.Env = b.env()
	start := time.Now()
	got, err := sh.Output()
	if err != nil || !strings.HasPrefix(string(got), "runs\n") {
		t.Fatalf("out=%q err=%v", got, err)
	}
	if d := time.Since(start); d < time.Second || d > 15*time.Second {
		t.Errorf("waited %v, the big build takes 6 s", d)
	}
	// It holds the place while its shell lives, and says which chat it is for.
	if !strings.Contains(string(got), `"label": "gradlew test"`) || !strings.Contains(string(got), `"from": "Cart screen"`) {
		t.Errorf("status while it runs: %s", got)
	}
	// An unknown ticket never holds a command up.
	start = time.Now()
	c := exec.Command(b.bin, "wait", "999")
	c.Env = b.env()
	if err := c.Run(); err != nil || time.Since(start) > time.Second {
		t.Errorf("unknown ticket: %v after %v", err, time.Since(start))
	}
}

// An agent may ignore the request. Asking again would go on forever.
func TestABackgroundCommandIsSentBackOnce(t *testing.T) {
	b := newBusy(t, "30")
	if out, _ := b.hook("hook", "./gradlew test", true); !strings.Contains(out, "deny") {
		t.Fatalf("out = %q", out)
	}
	out, took := b.hook("hook", "./gradlew test", true, "CHILL_MAX_WAIT=3s")
	if strings.Contains(out, "deny") || took < 2*time.Second {
		t.Errorf("the second time it should wait here: %q after %v", out, took)
	}
}

func TestAnAgentLearnsWhatItsCommandWaitedFor(t *testing.T) {
	b := newBusy(t, "3")
	out, took := b.hook("hook", "./gradlew test", false)
	if took < time.Second {
		t.Fatalf("it didn't wait: %v", took)
	}
	if !strings.Contains(out, "additionalContext") || !strings.Contains(out, "big build") || strings.Contains(out, "permissionDecision") {
		t.Errorf("out = %q", out)
	}
}

func TestACommandThatStopsTheRunningBuildDoesNotWaitForIt(t *testing.T) {
	b := newBusy(t, "0") // the place is free again in a moment
	stuck := exec.Command("sleep", "60")
	if err := stuck.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stuck.Process.Kill(); stuck.Wait() })
	ps := fmt.Sprintf("%d 1 /usr/bin/xcodebuild test -scheme App -destination id=AAA\n", stuck.Process.Pid)
	os.WriteFile(os.Getenv("CHILL_TEST_PS"), []byte(ps), 0o600)
	test := "xcodebuild test -scheme App -destination id=AAA"
	if _, took := b.hook("hook", test, false, "CHILL_MAX_WAIT=3s"); took < 2*time.Second {
		t.Fatalf("a build runs, the next one should wait: %v", took)
	}
	for _, kill := range []string{fmt.Sprintf("kill %d; sleep 1; ", stuck.Process.Pid), `P=$(pgrep -f "xcodebuild test.*App"); kill $P; `} {
		if _, took := b.hook("hook", kill+test, false, "CHILL_MAX_WAIT=5s"); took > 2*time.Second {
			t.Errorf("%q waited %v for the build it stops", kill, took)
		}
		os.RemoveAll(filepath.Join(b.home, "state"))
	}
}

func TestSmallJobsRunBesideABuild(t *testing.T) {
	b := newBusy(t, "30")
	if out, took := b.hook("hook", "pytest tests/test_cart.py", false); took > time.Second || out != "" {
		t.Errorf("one test file waited %v: %q", took, out)
	}
	if _, took := b.hook("hook", "pytest", false, "CHILL_MAX_WAIT=2s"); took < time.Second {
		t.Errorf("all tests should wait, they took %v", took)
	}
}
