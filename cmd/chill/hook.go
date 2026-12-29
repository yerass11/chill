package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/queue"
	"github.com/yerass11/chill/internal/system"
)

// hookCommand reads the JSON a coding agent passes to a hook before or after
// a tool call and returns the shell command, if the tool runs one. Claude Code
// and Codex send {"tool_name": "Bash", "tool_input": {"command": ...}}; Gemini
// CLI names its tool run_shell_command; Copilot CLI sends the runtime name
// bash, or with camelCase events {"toolName": ..., "toolArgs": ...}, where
// toolArgs may itself be a JSON string.
func hookCommand(b []byte) (string, bool) {
	var in struct {
		ToolName  string          `json:"tool_name"`
		ToolInput json.RawMessage `json:"tool_input"`
		CamelName string          `json:"toolName"`
		CamelArgs json.RawMessage `json:"toolArgs"`
		ToolCall  struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"args"`
		} `json:"toolCall"` // Antigravity
	}
	if json.Unmarshal(b, &in) != nil {
		return "", false
	}
	name, args := in.ToolName, in.ToolInput
	if name == "" {
		name, args = in.CamelName, in.CamelArgs
	}
	if name == "" {
		name, args = in.ToolCall.Name, in.ToolCall.Args
	}
	switch name {
	case "Bash", "bash", "exec_command", "shell", "local_shell", "run_shell_command", "run_command":
	default:
		return "", false
	}
	var str string
	if json.Unmarshal(args, &str) == nil {
		args = json.RawMessage(str) // arguments sent as a JSON string
	}
	var input struct {
		Command     json.RawMessage `json:"command"`
		CommandLine json.RawMessage `json:"CommandLine"` // Antigravity
	}
	if json.Unmarshal(args, &input) != nil {
		return "", false
	}
	if len(input.Command) == 0 {
		input.Command = input.CommandLine
	}
	var s string
	if json.Unmarshal(input.Command, &s) == nil {
		return s, s != ""
	}
	var argv []string
	if json.Unmarshal(input.Command, &argv) == nil && len(argv) > 0 {
		// ["bash", "-lc", "script"]: the script is the command.
		if len(argv) == 3 && (argv[1] == "-c" || argv[1] == "-lc") {
			switch filepath.Base(argv[0]) {
			case "sh", "bash", "zsh", "dash":
				return argv[2], true
			}
		}
		return strings.Join(argv, " "), true
	}
	return "", false
}

// hookDir is the folder the agent's command will run in: the one the agent
// names, or else the hook's own.
func hookDir(b []byte) string {
	var in struct {
		Cwd string `json:"cwd"`
	}
	if json.Unmarshal(b, &in) == nil && filepath.IsAbs(in.Cwd) {
		return in.Cwd
	}
	dir, _ := os.Getwd()
	return dir
}

// inBackground reports a command that the agent doesn't wait for (Claude
// Code's run_in_background).
func inBackground(b []byte) bool {
	var in struct {
		ToolInput struct {
			Background bool `json:"run_in_background"`
		} `json:"tool_input"`
	}
	return json.Unmarshal(b, &in) == nil && in.ToolInput.Background
}

// cmdHook runs as an agent's PreToolUse hook. It never blocks a command for
// good and never fails it: on any problem the command just runs.
func cmdHook(stdin io.Reader) int {
	if disabled() {
		return 0
	}
	b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return 0
	}
	command, ok := hookCommand(b)
	if !ok || strings.Contains(command, "chill run") {
		return 0
	}
	touch(command)
	job, heavy := detect.ClassifyIn(hookDir(b), command)
	if !heavy {
		return 0
	}

	pid := os.Getpid()
	owner := agent()

	maxWait := 30 * time.Minute
	if d, err := time.ParseDuration(os.Getenv("CHILL_MAX_WAIT")); err == nil && d > 0 {
		maxWait = d
	}
	ctx, cancel := context.WithTimeout(context.Background(), maxWait)
	defer cancel()

	l := &looker{}
	if autoTidy() && job.Kind != "android" {
		// A Gradle build would use the daemon itself.
		if s, err := store().Load(); err == nil {
			if v, m := l.look(); m.Available > 0 && m.Available < queue.Need(&s, job.Label) {
				l.tidyGradle(&s, v)
			}
		}
	}
	w := queue.Waiter{Store: store(), Look: l.look, Override: maxOverride()}
	res, err := w.Wait(ctx, queue.Entry{PID: pid, Owner: owner, Label: job.Label, Devices: l.canon(job.Devices), Script: job.Script})
	if err == nil {
		remember(job.Label, res.Waited, "agent")
	}
	return 0
}

// agent is the process the agent's commands run under: the agent that
// started this hook through a shell.
func agent() int {
	owner := os.Getppid()
	if procs, _, err := system.Procs(); err == nil {
		if a := detect.NewTree(procs).AgentOf(os.Getpid()); a > 0 {
			owner = a
		}
	}
	return owner
}

// cmdHookDone runs as an agent's PostToolUse hook. The command has ended, so
// if it was a build that got a turn, the turn goes back now: a quick build may
// end before chill ever sees its process, and the turn would otherwise hold a
// place until it expires. A command in the background has only started: its turn
// waits for the build to show up.
func cmdHookDone(stdin io.Reader) int {
	if disabled() {
		return 0
	}
	b, err := io.ReadAll(io.LimitReader(stdin, 1<<20))
	if err != nil {
		return 0
	}
	command, ok := hookCommand(b)
	if !ok || strings.Contains(command, "chill run") {
		return 0
	}
	job, heavy := detect.ClassifyIn(hookDir(b), command)
	if !heavy {
		return 0
	}
	owner := agent()
	l := &looker{}
	if inBackground(b) {
		l.awaitStart(owner, job.Label)
		return 0
	}
	v, _ := l.look()
	_ = store().Update(func(s *queue.State) error {
		// A build seen running has already used up its turn: don't free
		// another one of the same agent's in its place.
		queue.Prune(s, time.Now(), v)
		queue.Done(s, owner, job.Label)
		return nil
	})
	return 0
}

// remember counts a build in chill stats and adds its wait, if it had to wait,
// to ~/.chill/history.jsonl, which chill status shows.
func remember(label string, waited time.Duration, via string) {
	addStats(func(t *totals) { t.wait(waited) })
	if waited < time.Second {
		return
	}
	path := filepath.Join(home(), "history.jsonl")
	line, _ := json.Marshal(historyEntry{At: time.Now(), Label: label, WaitedSeconds: int(waited.Seconds()), Via: via})
	_ = os.MkdirAll(home(), 0o700)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write(append(line, '\n'))
	f.Close()
	trimHistory(path, 1000, 500)
}

type historyEntry struct {
	At            time.Time `json:"at"`
	Label         string    `json:"label"`
	WaitedSeconds int       `json:"waited_s"`
	Via           string    `json:"via"`
}

// trimHistory keeps the file from growing forever: past max lines it keeps the
// last keep.
func trimHistory(path string, max, keep int) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) <= max {
		return
	}
	_ = os.WriteFile(path, []byte(strings.Join(lines[len(lines)-keep:], "\n")+"\n"), 0o600)
}

func readHistory(n int) []historyEntry {
	b, err := os.ReadFile(filepath.Join(home(), "history.jsonl"))
	if err != nil {
		return nil
	}
	var out []historyEntry
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var h historyEntry
		if json.Unmarshal([]byte(line), &h) == nil {
			out = append(out, h)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

// awaitStart gives a background command two seconds to show its build or its
// script, so that the turn is tied to them and ends when they do. If neither
// shows up, the turn stays until it expires.
func (l *looker) awaitStart(owner int, label string) {
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		started := true
		v, _ := l.look()
		err := store().Update(func(s *queue.State) error {
			queue.Prune(s, time.Now(), v)
			for _, g := range s.Granted {
				if g.Owner == owner && g.Label == label && !g.Pinned {
					started = false
				}
			}
			return nil
		})
		if started || err != nil {
			return
		}
	}
}
