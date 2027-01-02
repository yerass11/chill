package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// call is what an agent says about the command it is about to run, besides
// the command itself.
type call struct {
	Event      string `json:"hook_event_name"`
	Cwd        string `json:"cwd"`
	Transcript string `json:"transcript_path"`
	ToolInput  struct {
		Background bool `json:"run_in_background"` // Claude Code: the agent doesn't wait for it
	} `json:"tool_input"`
}

func readCall(b []byte) call {
	var c call
	_ = json.Unmarshal(b, &c)
	return c
}

// dir is the folder the command will run in: the one the agent names, or else
// the hook's own.
func (c call) dir() string {
	if filepath.IsAbs(c.Cwd) {
		return c.Cwd
	}
	dir, _ := os.Getwd()
	return dir
}

// claude reports a call from Claude Code, which reads what a hook prints in a
// form of its own.
func (c call) claude() bool {
	return strings.Contains(c.Transcript, "/projects/") && !strings.Contains(c.Transcript, "/.codex/")
}

// from names whoever runs the command, for the others in line: the title of
// the chat in Claude Code, or else the project dir is in.
func (c call) from(dir string) string {
	if c.claude() {
		if t := chatTitle(c.Transcript); t != "" {
			return t
		}
	}
	return project(dir)
}

// chatTitle reads a chat's title at the end of its transcript. Claude Code
// writes it there again and again; the file itself may be huge.
func chatTitle(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 1 << 20
	if info, err := f.Stat(); err == nil && info.Size() > tail {
		if _, err := f.Seek(-tail, io.SeekEnd); err != nil {
			return ""
		}
	}
	b, _ := io.ReadAll(io.LimitReader(f, 2*tail))
	title := ""
	for _, kind := range []string{"custom-title", "ai-title"} {
		i := bytes.LastIndex(b, []byte(`"type":"`+kind+`"`))
		if i < 0 {
			continue
		}
		start := bytes.LastIndexByte(b[:i], '\n') + 1
		line, _, _ := bytes.Cut(b[start:], []byte("\n"))
		var t struct {
			Custom string `json:"customTitle"`
			AI     string `json:"aiTitle"`
		}
		if json.Unmarshal(line, &t) == nil && t.Custom+t.AI != "" {
			title = t.Custom + t.AI
			break
		}
	}
	if r := []rune(title); len(r) > 60 {
		title = string(r[:59]) + "…"
	}
	return title
}

// project is the name of the repository dir is in, or of dir itself.
func project(dir string) string {
	if dir == "" {
		return ""
	}
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return filepath.Base(d)
		}
		if d == filepath.Dir(d) {
			return filepath.Base(dir)
		}
	}
}

var waitsItself = regexp.MustCompile(`\bchill wait (\d+)`)

// ticketIn finds the ticket of a command that waits by itself, or 0.
func ticketIn(command string) int {
	m := waitsItself.FindStringSubmatch(command)
	if m == nil {
		return 0
	}
	id, _ := strconv.Atoi(m[1])
	return id
}

// say prints what Claude Code should know, next to the command's result.
func say(text string) {
	answer(map[string]any{"hookEventName": "PreToolUse", "additionalContext": text})
}

// sendBack keeps a command from starting and says what to run instead.
func sendBack(text string) {
	answer(map[string]any{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": text})
}

func answer(out map[string]any) {
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": out})
	os.Stdout.Write(append(b, '\n'))
}
