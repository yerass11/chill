package detect

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Proc is one line of ps: a process, its parent and its arguments as ps joins them.
type Proc struct {
	PID, PPID int
	Args      string
	CPU       time.Duration // processor time used so far
	Age       time.Duration // since it started
}

// Build is a heavy build running right now.
type Build struct {
	PID     int
	Kind    string
	Label   string
	Devices []string
	Tests   bool          // xcodebuild runs tests, on a device or the Mac itself
	Bytes   uint64        // memory it takes now, when known
	Age     time.Duration // since it started
	Work    Work
}

// InfoFunc returns a process's exact argv and environment, or nil when they
// can't be read.
type InfoFunc func(pid int) ([]string, map[string]string)

// ParsePS reads the output of `ps -A -o pid=,ppid=,args=`.
func ParsePS(out string) []Proc {
	var procs []Proc
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			continue
		}
		args := strings.TrimSpace(line)
		args = strings.TrimSpace(strings.TrimPrefix(args, f[0]))
		args = strings.TrimSpace(strings.TrimPrefix(args, f[1]))
		procs = append(procs, Proc{PID: pid, PPID: ppid, Args: args})
	}
	return procs
}

// RunningBuilds finds the heavy builds among procs. A build that runs inside
// another one (xcodebuild under fastlane's xcodebuild, say) counts once.
func RunningBuilds(procs []Proc, info InfoFunc) []Build {
	tree := NewTree(procs)
	var found []Build
	heavy := map[int]bool{}
	for _, p := range procs {
		if b, ok := buildOf(p, info); ok {
			b.Age = p.Age
			found = append(found, b)
			heavy[p.PID] = true
		}
	}
	var top []Build
	for _, b := range found {
		nested := false
		for _, a := range tree.Ancestors(b.PID) {
			if heavy[a] {
				nested = true
				break
			}
		}
		if !nested {
			top = append(top, b)
		}
	}
	return top
}

const (
	gradleWrapperMain = "org.gradle.wrapper.GradleWrapperMain"
	gradleMain        = "org.gradle.launcher.GradleMain"
)

func buildOf(p Proc, info InfoFunc) (Build, bool) {
	isXcodebuild := looksLikeXcodebuild(p.Args)
	isGradle := strings.Contains(p.Args, gradleWrapperMain) || strings.Contains(p.Args, gradleMain)
	first := p.Args
	if i := strings.IndexByte(first, ' '); i >= 0 {
		first = first[:i]
	}
	isSwift := filepath.Base(first) == "swift-build" || filepath.Base(first) == "swift-test"
	if !isXcodebuild && !isGradle && !isSwift {
		return otherBuild(p, filepath.Base(first), info)
	}
	argv, env := info(p.PID)
	if len(argv) == 0 {
		argv = strings.Fields(p.Args)
	}
	if env == nil {
		env = map[string]string{}
	}
	switch {
	case isXcodebuild:
		if hasAny(argv[1:], xcodebuildQuickFlags) {
			return Build{}, false
		}
		return Build{PID: p.PID, Kind: "ios", Label: label(argv), Devices: iosDestinations(argv[1:]),
			Tests: hasAny(argv[1:], []string{"test", "test-without-building"})}, true
	case isGradle:
		words := []string{"gradle"}
		for i, a := range argv {
			if a == gradleWrapperMain || a == gradleMain {
				words = append(words, argv[i+1:]...)
				break
			}
		}
		return Build{PID: p.PID, Kind: "android", Label: label(words), Devices: devicesFor("android", words, env)}, true
	default:
		return Build{PID: p.PID, Kind: "swift", Label: label(argv)}, true
	}
}

// looksLikeXcodebuild reports whether ps arguments start with the xcodebuild
// binary (its path may contain spaces, as in "Xcode 26.app").
func looksLikeXcodebuild(args string) bool {
	if args == "xcodebuild" || strings.HasPrefix(args, "xcodebuild ") {
		return true
	}
	i := strings.Index(args, "/xcodebuild")
	if i < 0 || !strings.HasPrefix(args, "/") || strings.Contains(args[:i], " -") {
		return false
	}
	rest := args[i+len("/xcodebuild"):]
	return rest == "" || rest[0] == ' '
}

// Tree answers questions about parents and children.
type Tree struct {
	parent map[int]int
	args   map[int]string
}

// NewTree indexes procs by PID.
func NewTree(procs []Proc) Tree {
	t := Tree{parent: map[int]int{}, args: map[int]string{}}
	for _, p := range procs {
		t.parent[p.PID] = p.PPID
		t.args[p.PID] = p.Args
	}
	return t
}

// Ancestors lists pid's parent, grandparent and so on, up to launchd.
func (t Tree) Ancestors(pid int) []int {
	var out []int
	seen := map[int]bool{pid: true}
	for p := t.parent[pid]; p > 1 && !seen[p]; p = t.parent[p] {
		out = append(out, p)
		seen[p] = true
	}
	return out
}

// DescendsFrom reports whether root is an ancestor of pid.
func (t Tree) DescendsFrom(pid, root int) bool {
	for _, a := range t.Ancestors(pid) {
		if a == root {
			return true
		}
	}
	return false
}

// Alive reports whether pid was in the list.
func (t Tree) Alive(pid int) bool {
	_, ok := t.parent[pid]
	return ok
}

// AgentOf finds the program that started pid through one or more shells: the
// coding agent when pid is a hook.
func (t Tree) AgentOf(pid int) int {
	for _, a := range t.Ancestors(pid) {
		if !isShell(t.args[a]) {
			return a
		}
	}
	return 0
}

// ShellsRunning finds the shells under root that run a script with this file
// name. Of nested ones it lists the outermost, which lasts as long as the whole
// command.
func (t Tree) ShellsRunning(name string, root int) []int {
	runs := func(pid int) bool { return isShell(t.args[pid]) && strings.Contains(t.args[pid], name) }
	var out []int
	for pid := range t.args {
		if !runs(pid) {
			continue
		}
		for _, a := range t.Ancestors(pid) {
			if a == root {
				out = append(out, pid)
				break
			}
			if runs(a) {
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

func isShell(args string) bool {
	first := args
	if i := strings.IndexByte(first, ' '); i >= 0 {
		first = first[:i]
	}
	switch strings.TrimPrefix(filepath.Base(first), "-") {
	case "sh", "bash", "zsh", "dash", "fish", "ksh", "env", "nohup", "timeout":
		return true
	}
	return false
}

const mavenLauncher = "org.codehaus.plexus.classworlds.launcher.Launcher"

// otherBuild recognizes builds and test runs outside mobile, started by hand
// or by an agent, with the same rules as a command an agent is about to run.
func otherBuild(p Proc, head string, info InfoFunc) (Build, bool) {
	candidate := knownHeads[head] || interpreter(head) ||
		head == "java" && strings.Contains(p.Args, mavenLauncher)
	if !candidate {
		return Build{}, false
	}
	argv, env := info(p.PID)
	if len(argv) == 0 {
		argv = strings.Fields(p.Args)
	}
	kind, words, _ := classifySegment(commandWords(argv))
	if kind == "" || !countedByHand[kind] {
		return Build{}, false
	}
	return Build{PID: p.PID, Kind: kind, Label: label(words), Devices: devicesFor(kind, words, env)}, true
}

// countedByHand lists the kinds a process started by hand counts as. Package
// scripts and JS test runners are left out: in a terminal they often watch
// forever (npm test, vitest), and the real build under a script (next build,
// vite build) counts on its own. Mobile wrappers such as expo run keep a dev
// server going; their xcodebuild and Gradle children count instead.
var countedByHand = map[string]bool{
	"rust": true, "go": true, "docker": true, "web": true, "python": true,
	"jvm": true, "dotnet": true, "bazel": true, "cmake": true,
}

var knownHeads = map[string]bool{
	"cargo": true, "go": true, "docker": true, "docker-compose": true, "mvn": true,
	"dotnet": true, "bazel": true, "bazelisk": true, "cmake": true, "pytest": true,
	"tox": true, "bun": true, "pnpm": true, "yarn": true, "npm": true,
}

func interpreter(head string) bool {
	return head == "node" || head == "bun" || strings.HasPrefix(head, "python")
}

// commandWords turns a process's argv into the words a person would type:
// "node …/node_modules/jest/bin/jest.js -i" is "jest -i", "python …/bin/tox"
// is "tox", and Maven's java launcher is "mvn".
func commandWords(argv []string) []string {
	if len(argv) == 0 {
		return argv
	}
	head := filepath.Base(argv[0])
	if head == "java" {
		for i, a := range argv {
			if a == mavenLauncher {
				return append([]string{"mvn"}, argv[i+1:]...)
			}
		}
		return argv
	}
	if !interpreter(head) {
		return argv
	}
	i := 1
	for i < len(argv) && strings.HasPrefix(argv[i], "-") {
		if argv[i] == "-m" { // python -m pytest: the rules read -m themselves
			return argv
		}
		i++
	}
	if i >= len(argv) {
		return argv
	}
	return append([]string{scriptName(argv[i])}, argv[i+1:]...)
}

// scriptName names the tool a script file belongs to: its package under
// node_modules, or the file's own name.
func scriptName(path string) string {
	path = filepath.Clean(path)
	if i := strings.LastIndex(path, "/node_modules/"); i >= 0 {
		parts := strings.Split(path[i+len("/node_modules/"):], "/")
		switch {
		case parts[0] == "@playwright":
			return "playwright"
		case parts[0] != ".bin" && !strings.HasPrefix(parts[0], "@"):
			return parts[0]
		}
	}
	name := filepath.Base(path)
	if j := strings.IndexByte(name, '.'); j > 0 {
		name = name[:j]
	}
	return name
}
