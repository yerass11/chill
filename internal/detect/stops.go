package detect

import (
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Stopped says which processes a command stops before it starts its own build.
// An agent does that with its own stuck build: "kill 123; xcodebuild test".
type Stopped struct {
	pids  []int
	full  []*regexp.Regexp // pkill -f: any part of the command line
	part  []*regexp.Regexp // pkill: any part of the program's name
	exact []string         // killall: the program's name
}

// StopsIn reads a command that will run in dir, up to its first build.
func StopsIn(dir, command string) Stopped {
	var s, looked Stopped // looked: found by pgrep, not stopped yet
	at := newPlace(dir)
	for _, words := range splitCommands(command) {
		words = skipKeywords(words)
		if at.follow(words) {
			continue
		}
		if _, build := at.command(words); build {
			break
		}
		viaXargs := false
		if words, _ = stripPrefixes(words, map[string]string{}); len(words) > 0 && words[0] == "xargs" {
			words, viaXargs = skipFlags(words[1:]), true
		}
		if len(words) == 0 {
			continue
		}
		switch filepath.Base(words[0]) {
		case "pgrep":
			looked.byPattern(words[1:])
		case "pkill":
			s.byPattern(words[1:])
		case "killall":
			for _, w := range words[1:] {
				if !strings.HasPrefix(w, "-") {
					s.exact = append(s.exact, w)
				}
			}
		case "kill":
			s.byPID(words[1:], viaXargs, looked)
		}
	}
	return s
}

// Stops is StopsIn for a command whose folder is unknown.
func Stops(command string) Stopped { return StopsIn("", command) }

// byPID reads kill's arguments: numbers, or what an earlier pgrep found.
func (s *Stopped) byPID(args []string, found bool, looked Stopped) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-0" || a == "-l" || a == "-L": // only asks
			return
		case a == "-s" || a == "-n":
			i++
		case strings.HasPrefix(a, "-"):
		case strings.Contains(a, "pgrep"): // "$(pgrep -f name)"
			for _, words := range splitCommands(strings.TrimPrefix(a, "$")) {
				if words[0] == "pgrep" {
					s.byPattern(words[1:])
				}
			}
		case strings.HasPrefix(a, "$") && a != "$!" && a != "$$":
			found = true
		default:
			if pid, err := strconv.Atoi(a); err == nil && pid > 1 {
				s.pids = append(s.pids, pid)
			}
		}
	}
	if found {
		s.full = append(s.full, looked.full...)
		s.part = append(s.part, looked.part...)
	}
}

var fullFlag = regexp.MustCompile(`^-[a-z]*f[a-z]*$`)

// byPattern reads the arguments pkill and pgrep share.
func (s *Stopped) byPattern(args []string) {
	full, pattern := false, ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case in(a, "-u", "-U", "-g", "-G", "-t", "-P"):
			i++
		case a == "-0":
			return
		case fullFlag.MatchString(a):
			full = true
		case !strings.HasPrefix(a, "-"):
			pattern = a
		}
	}
	if pattern == "" || strings.Contains(pattern, "$") {
		return
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		re = regexp.MustCompile(regexp.QuoteMeta(pattern))
	}
	if full {
		s.full = append(s.full, re)
	} else {
		s.part = append(s.part, re)
	}
}

// Hits reports whether the command stops process p.
func (s Stopped) Hits(p Proc) bool {
	if slices.Contains(s.pids, p.PID) {
		return true
	}
	matches := func(text string) func(*regexp.Regexp) bool {
		return func(re *regexp.Regexp) bool { return re.MatchString(text) }
	}
	name := programName(p.Args)
	return slices.ContainsFunc(s.full, matches(p.Args)) ||
		slices.ContainsFunc(s.part, matches(name)) || slices.Contains(s.exact, name)
}

func programName(args string) string {
	if looksLikeXcodebuild(args) {
		return "xcodebuild"
	}
	first, _, _ := strings.Cut(args, " ")
	return filepath.Base(first)
}
