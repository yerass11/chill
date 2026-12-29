package detect

import (
	"maps"
	"os"
	"path/filepath"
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
	depth int
}

// ClassifyIn is Classify for a command that will run in dir. It also looks into
// the shell scripts the command runs.
func ClassifyIn(dir, command string) (Job, bool) {
	return classify(command, &place{dir: dir, vars: map[string]string{}})
}

func classify(command string, at *place) (Job, bool) {
	var job Job
	found := false
	add := func(j Job) {
		if !found {
			job.Kind, job.Label = j.Kind, j.Label
			found = true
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
		kind, words, env := classifySegment(seg)
		if kind == "" {
			if j, ok := at.inside(seg); ok {
				add(j)
			}
			continue
		}
		add(at.job(kind, words, env))
	}
	return job, found
}

func (at *place) job(kind string, words []string, env map[string]string) Job {
	j := Job{Kind: kind, Label: label(words)}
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
	if packageScript || len(words) == 0 || at.depth >= maxDepth {
		return Job{}, false
	}
	if !in(filepath.Base(words[0]), "sh", "bash", "zsh", "dash", "ksh") {
		// Programs run by their path are read only if their name says they're
		// shell scripts: many tools are small shell wrappers.
		if strings.Contains(words[0], "/") && in(filepath.Ext(words[0]), ".sh", ".bash", ".zsh", ".command") {
			return at.script(words, env)
		}
		return Job{}, false
	}
	for args := words[1:]; len(args) > 0; args = args[1:] {
		flag := args[0]
		switch {
		case !strings.HasPrefix(flag, "-") && !strings.HasPrefix(flag, "+"):
			if kind, w, e := classifySegment(args); kind != "" { // sh gradlew test
				maps.Copy(env, e)
				return at.job(kind, w, env), true
			}
			return at.script(args, env)
		case strings.HasPrefix(flag, "--"):
		case strings.Contains(flag, "n"): // only checks the syntax
			return Job{}, false
		case strings.Contains(flag, "c"):
			if len(args) < 2 {
				return Job{}, false
			}
			return classify(args[1], &place{dir: at.dir, vars: maps.Clone(at.vars), depth: at.depth + 1})
		case strings.HasSuffix(flag, "o") && len(args) > 1: // -o pipefail
			args = args[1:]
		}
	}
	return Job{}, false
}

// script looks for a build in a script's text; words are its path and arguments.
func (at *place) script(words []string, env map[string]string) (Job, bool) {
	path := at.path(words[0])
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScript {
		return Job{}, false
	}
	text, err := os.ReadFile(path)
	// A script that calls chill run takes its turn itself. With one more turn
	// for the script, the two would wait for each other.
	if err != nil || strings.Contains(string(text), "chill run") {
		return Job{}, false
	}
	vars := map[string]string{"0": path}
	for name, value := range env {
		vars[name] = at.expand(value)
	}
	for i, arg := range words[1:] {
		vars[strconv.Itoa(i+1)] = at.expand(arg)
	}
	return classify(string(text), &place{dir: at.dir, vars: vars, depth: at.depth + 1})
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
