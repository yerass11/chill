package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHookCommand(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{`{"tool_name":"Bash","tool_input":{"command":"xcodebuild build"}}`, "xcodebuild build", true},
		{`{"tool_name":"Bash","tool_input":{"command":["bash","-lc","./gradlew test"]}}`, "./gradlew test", true},
		{`{"tool_name":"Bash","tool_input":{"command":["./gradlew","test"]}}`, "./gradlew test", true},
		{`{"tool_name":"Edit","tool_input":{"file_path":"a"}}`, "", false},
		// Gemini CLI: BeforeTool and AfterTool.
		{`{"hook_event_name":"BeforeTool","tool_name":"run_shell_command","tool_input":{"command":"swift build","description":"Build"}}`, "swift build", true},
		// Copilot CLI: VS Code style payloads use the runtime tool name.
		{`{"hook_event_name":"PostToolUse","tool_name":"bash","tool_input":{"command":"./gradlew test"}}`, "./gradlew test", true},
		// Copilot CLI: camelCase events; toolArgs may come as a JSON string.
		{`{"toolName":"bash","toolArgs":{"command":"xcodebuild test"}}`, "xcodebuild test", true},
		{`{"toolName":"bash","toolArgs":"{\"command\":\"fastlane beta\"}"}`, "fastlane beta", true},
		{`{"toolName":"view","toolArgs":{"path":"a"}}`, "", false},
		// Antigravity, native hooks.json: toolCall with run_command.
		{`{"hookEventName":"PreToolUse","toolCall":{"id":"t1","name":"run_command","args":{"CommandLine":"xcodebuild -scheme App build","WaitMsBeforeAsync":5000}}}`, "xcodebuild -scheme App build", true},
		{`{"toolCall":{"id":"t2","name":"read_file","args":{"Path":"/a"}}}`, "", false},
		// Antigravity, portable Agent Plugins hooks.
		{`{"hook_event_name":"PreToolUse","tool_name":"run_command","tool_input":{"CommandLine":"./gradlew assembleDebug"}}`, "./gradlew assembleDebug", true},
		{`not json`, "", false},
	}
	for _, c := range cases {
		got, ok := hookCommand([]byte(c.in))
		if got != c.want || ok != c.ok {
			t.Errorf("hookCommand(%s) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestSplitRunArgs(t *testing.T) {
	opts, cmd, err := splitRunArgs([]string{"--label", "UI tests", "--device", "ios:name=iPhone 17", "--", "./test.sh", "-v"})
	if err != nil {
		t.Fatal(err)
	}
	if opts.label != "UI tests" || len(opts.devices) != 1 || opts.devices[0] != "ios:name=iPhone 17" {
		t.Errorf("opts = %+v", opts)
	}
	if strings.Join(cmd, " ") != "./test.sh -v" {
		t.Errorf("cmd = %q", cmd)
	}
	if _, _, err := splitRunArgs([]string{"--label"}); err == nil {
		t.Error("want an error for --label without a value")
	}
	if _, cmd, _ := splitRunArgs([]string{"make", "build"}); strings.Join(cmd, " ") != "make build" {
		t.Errorf("without --, cmd = %q", cmd)
	}
}

// built is the command, compiled once for all tests. TestMain deletes it.
var built = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "chill-test")
	if err != nil {
		return "", err
	}
	bin := filepath.Join(dir, "chill")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		return bin, fmt.Errorf("go build: %v\n%s", err, out)
	}
	// Launch it once, so the slow first launch of a new binary (macOS checks
	// it) doesn't count in the timings of the tests.
	return bin, exec.Command(bin, "version").Run()
})

// buildChill returns the compiled command, which sees no processes yet.
func buildChill(t *testing.T) string {
	t.Helper()
	empty := filepath.Join(t.TempDir(), "ps.txt")
	os.WriteFile(empty, nil, 0o600)
	t.Setenv("CHILL_TEST_PS", empty)
	bin, err := built()
	if err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRunTakesTurnsWithLimitOne(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()
	marks := filepath.Join(t.TempDir(), "marks")
	// Each job writes when it starts and ends; with a limit of 1 they must not overlap.
	job := func(name string) *exec.Cmd {
		c := exec.Command(bin, "run", "--label", name, "--", "sh", "-c",
			"echo start-"+name+" >> "+marks+"; sleep 1; echo end-"+name+" >> "+marks)
		c.Env = append(os.Environ(), "CHILL_HOME="+home, "CHILL_MAX=1")
		return c
	}
	a, b := job("a"), job("b")
	if err := a.Start(); err != nil {
		t.Fatal(err)
	}
	// Start b only once a has its turn. A fixed pause isn't enough: the first
	// launch of a freshly built binary can take a few hundred milliseconds on
	// macOS while the system checks it, and then b would get in line first.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if got, _ := os.ReadFile(marks); strings.Contains(string(got), "start-a") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a never started")
		}
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	if err := a.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := b.Wait(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(marks)
	want := "start-a\nend-a\nstart-b\nend-b\n"
	if string(got) != want {
		t.Errorf("order:\n%s\nwant:\n%s", got, want)
	}
}

func TestRunPassesExitCode(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	c := exec.Command(bin, "run", "--", "sh", "-c", "exit 7")
	c.Env = append(os.Environ(), "CHILL_HOME="+t.TempDir())
	err := c.Run()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 7 {
		t.Errorf("err = %v, want exit code 7", err)
	}
}

func TestHookLetsLightCommandsThroughAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	c := exec.Command(bin, "hook")
	c.Env = append(os.Environ(), "CHILL_HOME="+t.TempDir())
	c.Stdin = strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"ls -la"}}`)
	start := time.Now()
	out, err := c.Output()
	if err != nil || len(out) != 0 {
		t.Errorf("out=%q err=%v", out, err)
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Errorf("took %v", d)
	}
}

func TestHookWaitsForARunningBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()
	env := append(os.Environ(), "CHILL_HOME="+home, "CHILL_MAX=1")
	// chill run holds the only place for 2 seconds.
	started := filepath.Join(t.TempDir(), "started")
	holder := exec.Command(bin, "run", "--", "sh", "-c", "touch "+started+"; sleep 2")
	holder.Env = env
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the holder never started")
		}
	}
	hook := exec.Command(bin, "hook")
	hook.Env = env
	hook.Stdin = strings.NewReader(`{"tool_name":"Bash","tool_input":{"command":"./gradlew assembleDebug"}}`)
	start := time.Now()
	if out, err := hook.Output(); err != nil || len(out) != 0 {
		t.Fatalf("out=%q err=%v", out, err)
	}
	waited := time.Since(start)
	holder.Wait()
	if waited < time.Second {
		t.Errorf("hook returned after %v; it should wait for the running job", waited)
	}
}

// A build can end before chill ever sees its process. Once the agent's command
// has finished, hook-done must give its turn back at once, not after GrantTTL.
func TestHookDoneFreesTheTurnOfAFinishedCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := buildChill(t)
	home := t.TempDir()
	env := append(os.Environ(), "CHILL_HOME="+home, "CHILL_MAX=1", "CHILL_MAX_WAIT=4s")
	input := `{"tool_name":"Bash","tool_input":{"command":"swift build"}}`
	hook := func(args ...string) time.Duration {
		c := exec.Command(bin, args...)
		c.Env = env
		c.Stdin = strings.NewReader(input)
		start := time.Now()
		if out, err := c.Output(); err != nil || len(out) != 0 {
			t.Fatalf("chill %v: out=%q err=%v", args, out, err)
		}
		return time.Since(start)
	}
	if d := hook("hook"); d > 2*time.Second {
		t.Fatalf("the first build should start at once, waited %v", d)
	}
	// The quick build ran and ended; its process was never seen.
	hook("hook-done")
	if d := hook("hook"); d > 2*time.Second {
		t.Errorf("the next build waited %v: the finished command still held its turn", d)
	}
}

// runHook passes one Bash call to a chill hook and returns the queue's state.
func runHook(t *testing.T, bin, home, step, input string) string {
	t.Helper()
	c := exec.Command(bin, step)
	c.Env = append(os.Environ(), "CHILL_HOME="+home, "CHILL_MAX=1")
	c.Stdin = strings.NewReader(input)
	if out, err := c.Output(); err != nil || len(out) != 0 {
		t.Fatalf("chill %s: out=%q err=%v", step, out, err)
	}
	state, _ := os.ReadFile(filepath.Join(home, "state", "state.json"))
	return string(state)
}

// The build may be inside a script; the agent says which folder it runs in.
func TestHookQueuesABuildInsideAScript(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin, dir := buildChill(t), t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "verify.sh"), []byte("./gradlew test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := runHook(t, bin, t.TempDir(), "hook", `{"cwd":"`+dir+`","tool_name":"Bash","tool_input":{"command":"bash verify.sh"}}`)
	if !strings.Contains(state, "gradlew test") {
		t.Errorf("no turn for the build in the script: %s", state)
	}
}

// A command sent to the background "ends" for the agent at once, before its
// build shows up. Its turn must stay until the build does.
func TestHookDoneKeepsTheTurnOfABackgroundCommand(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin, home := buildChill(t), t.TempDir()
	input := `{"tool_name":"Bash","tool_input":{"command":"swift build","run_in_background":true}}`
	runHook(t, bin, home, "hook", input)
	if state := runHook(t, bin, home, "hook-done", input); !strings.Contains(state, "swift build") {
		t.Errorf("the turn was given back before the build started: %s", state)
	}
}

// Nobody may be waiting while a background script runs. Its turn must still be
// tied to the script, or it would outlive a quick one by up to two minutes.
func TestHookDoneTiesTheTurnToABackgroundScript(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin, home, dir := buildChill(t), t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "verify.sh")
	if err := os.WriteFile(path, []byte("sleep 30\nswift build\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	input := `{"cwd":"` + dir + `","tool_name":"Bash","tool_input":{"command":"bash verify.sh","run_in_background":true}}`
	runHook(t, bin, home, "hook", input)
	script := exec.Command("bash", path)
	if err := script.Start(); err != nil {
		t.Fatal(err)
	}
	defer script.Wait()
	defer script.Process.Kill()
	ps := fmt.Sprintf("%d 1 agent\n%d %d bash %s\n", os.Getpid(), script.Process.Pid, os.Getpid(), path)
	if err := os.WriteFile(os.Getenv("CHILL_TEST_PS"), []byte(ps), 0o600); err != nil {
		t.Fatal(err)
	}
	state := runHook(t, bin, home, "hook-done", input)
	if !strings.Contains(state, `"pinned": true`) || !strings.Contains(state, fmt.Sprintf(`"owner": %d`, script.Process.Pid)) {
		t.Errorf("the turn should follow script %d: %s", script.Process.Pid, state)
	}
}
