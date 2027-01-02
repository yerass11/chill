package detect

import (
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// A build is often one step away from the command itself: inside a script the
// command runs (bash scripts/verify.sh) or a shell it starts (bash -c "...").
// This file follows such steps. It only reads scripts, it never runs anything,
// and whatever it can't work out counts as light: the command just runs.

const (
	maxDepth  = 3         // scripts that run scripts
	maxScript = 256 << 10 // bytes; larger files are hardly hand-written scripts
)

// place is where a shell command runs, as far as its text tells.
type place struct {
	dir   string            // current folder, "" if unknown
	vars  map[string]string // variables set so far; $0, $1... in a script
	funcs map[string]bool   // functions the text defines
	depth int
}

// function matches the start of a shell function: "name() {" or "function name".
var function = regexp.MustCompile(`(?m)(?:^|[\s;&|])(?:([\w-]+)\s*\(\s*\)|function\s+([\w-]+))`)

func newPlace(dir string) *place {
	return &place{dir: dir, vars: map[string]string{}, funcs: map[string]bool{}}
}

// ClassifyIn is Classify for a command that will run in dir. It also looks into
// the shell scripts the command runs.
func ClassifyIn(dir, command string) (Job, bool) {
	return newPlace(dir).classify(command)
}

func (at *place) classify(command string) (Job, bool) {
	for _, m := range function.FindAllStringSubmatch(command, -1) {
		at.funcs[m[1]+m[2]] = true
	}
	var job Job
	found := false
	add := func(j Job) {
		if !found {
			job.Kind, job.Label, job.Dir, job.Small = j.Kind, j.Label, j.Dir, j.Small
			found = true
		}
		job.Small = job.Small && j.Small
		job.Parts = append(job.Parts, j.Parts...)
		if job.Script == "" {
			job.Script = j.Script
		}
		for _, d := range j.Devices {
			job.Devices = appendUnique(job.Devices, d)
		}
	}
	for _, seg := range splitCommands(command) {
		seg = skipKeywords(seg)
		if at.follow(seg) {
			continue
		}
		if j, ok := at.command(seg); ok {
			add(j)
		}
	}
	return job, found
}

// command looks for a build in one simple command.
func (at *place) command(words []string) (Job, bool) {
	if kind, w, env := classifySegment(words); kind != "" {
		if kind == "fastlane" && !at.laneBuilds(w[1:]) {
			return Job{}, false
		}
		return at.job(kind, w, env), true
	}
	if j, ok := at.inside(words); ok {
		return j, true
	}
	// A function of the script's own may run its arguments:
	// step "Unit tests" ./gradlew test
	if words = withoutAssignments(words); len(words) > 0 && at.funcs[words[0]] {
		for i := 1; i < len(words); i++ {
			if at.funcs[words[i]] {
				continue
			}
			if j, ok := at.command(words[i:]); ok {
				return j, true
			}
		}
	}
	return Job{}, false
}

func (at *place) job(kind string, words []string, env map[string]string) Job {
	j := Job{Kind: kind, Label: label(words), Dir: at.dir, Small: namedTests(kind, words)}
	j.Parts = []Part{{j.Kind, j.Label}}
	for _, d := range devicesFor(kind, words, env) {
		// A device whose name stays unknown can't be told from another.
		if d = at.expand(d); !strings.Contains(d, "$") {
			j.Devices = append(j.Devices, d)
		}
	}
	return j
}

// skipKeywords drops shell keywords in front of a command: "do", "then", "{"...
func skipKeywords(words []string) []string {
	for len(words) > 0 && in(words[0], "do", "then", "else", "elif", "if", "while", "until", "!", "{") {
		words = words[1:]
	}
	return words
}

// follow notes a cd or variables being set, and reports whether that's all the
// command does.
func (at *place) follow(words []string) bool {
	if len(words) == 0 {
		return true
	}
	if words[0] == "cd" {
		to := "~"
		if len(words) > 1 {
			to = words[1]
		}
		at.dir = at.path(to)
		return true
	}
	if in(words[0], "export", "local", "readonly") {
		words = words[1:]
	}
	if len(withoutAssignments(words)) > 0 {
		return false
	}
	for _, w := range words {
		name, value, _ := assignment(w)
		at.vars[name] = at.expand(value)
	}
	return true
}

// inside looks for a build in the script or the shell command that words run.
func (at *place) inside(words []string) (Job, bool) {
	env := map[string]string{}
	words, packageScript := stripPrefixes(words, env)
	if packageScript || at.depth >= maxDepth {
		return Job{}, false
	}
	text, script := nested(words)
	if text != "" {
		return at.sub().classify(text)
	}
	if len(script) == 0 {
		return Job{}, false
	}
	if kind, w, e := classifySegment(script); kind != "" { // sh gradlew test
		maps.Copy(env, e)
		return at.job(kind, w, env), true
	}
	return at.script(script, env)
}

// nested is what a shell in words runs: the text after -c, or a script and its
// arguments.
func nested(words []string) (text string, script []string) {
	if len(words) == 0 {
		return "", nil
	}
	if !in(filepath.Base(words[0]), "sh", "bash", "zsh", "dash", "ksh") {
		// Programs run by their path are read only if their name says they're
		// shell scripts: many tools are small shell wrappers.
		if strings.Contains(words[0], "/") && in(filepath.Ext(words[0]), ".sh", ".bash", ".zsh", ".command") {
			return "", words
		}
		return "", nil
	}
	for args := words[1:]; len(args) > 0; args = args[1:] {
		flag := args[0]
		switch {
		case !strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "+"):
			return "", args
		case strings.HasPrefix(flag, "--"):
		case strings.Contains(flag, "n"): // only checks the syntax
			return "", nil
		case strings.Contains(flag, "c"):
			if len(args) < 2 {
				return "", nil
			}
			return args[1], nil
		case strings.HasSuffix(flag, "o") && len(args) > 1: // -o pipefail
			args = args[1:]
		}
	}
	return "", nil
}

// sub is the place of a shell started here.
func (at *place) sub() *place {
	sub := newPlace(at.dir)
	sub.vars, sub.depth = maps.Clone(at.vars), at.depth+1
	return sub
}

// script looks for a build in a script's text; words are its path and arguments.
func (at *place) script(words []string, env map[string]string) (Job, bool) {
	sub, text := at.open(words, env)
	// A script that calls chill run takes its turn itself. With one more turn
	// for the script, the two would wait for each other.
	if sub == nil || strings.Contains(text, "chill run") {
		return Job{}, false
	}
	job, ok := sub.classify(text)
	if ok {
		job.Script = filepath.Base(sub.vars["0"])
	}
	return job, ok
}

// open reads the script that words run, and the place its text runs in: nil if
// it can't be read.
func (at *place) open(words []string, env map[string]string) (*place, string) {
	path := at.path(words[0])
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScript {
		return nil, ""
	}
	text, err := os.ReadFile(path)
	if err != nil {
		return nil, ""
	}
	sub := newPlace(at.dir)
	sub.depth = at.depth + 1
	sub.vars["0"] = path
	for name, value := range env {
		sub.vars[name] = at.expand(value)
	}
	for i, arg := range words[1:] {
		sub.vars[strconv.Itoa(i+1)] = at.expand(arg)
	}
	return sub, string(text)
}

// path is the absolute path of a word, or "" if that can't be known.
func (at *place) path(word string) string {
	word = at.expand(word)
	if word == "~" || strings.HasPrefix(word, "~/") {
		word = os.Getenv("HOME") + word[1:]
	}
	switch {
	case strings.ContainsAny(word, "$`"):
		return ""
	case filepath.IsAbs(word):
		return filepath.Clean(word)
	case at.dir == "":
		return ""
	}
	return filepath.Join(at.dir, word)
}

// expand fills in the variables it knows, $1, ${NAME} and ${2:-default}, and
// leaves the rest as they are. Its results never go into a label: labels are
// kept in ~/.chill, and a value may be a secret.
func (at *place) expand(word string) string {
	if self, ok := at.vars["0"]; ok {
		word = strings.ReplaceAll(word, "$(dirname $0)", filepath.Dir(self))
	}
	return os.Expand(word, func(name string) string {
		plain, fallback, hasFallback := strings.Cut(name, ":-")
		if file, ok := strings.CutPrefix(name, fileMark); ok {
			return at.contents(file)
		}
		if v := at.vars[plain]; v != "" {
			return v
		}
		if v := os.Getenv(plain); v != "" {
			return v
		}
		if hasFallback {
			return at.expand(fallback)
		}
		return "$" + name
	})
}
