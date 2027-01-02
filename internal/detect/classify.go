// Package detect recognizes heavy builds and test runs: in a shell command an agent is
// about to run, and in the list of processes running on the machine.
package detect

import (
	"path/filepath"
	"slices"
	"strings"
)

// Job is a heavy command: a build or test run that should wait for its turn.
type Job struct {
	Kind    string   // ios, android, swift, flutter, fastlane, react-native, expo
	Label   string   // short human-readable command
	Devices []string // devices it needs alone, such as "ios:name=iPhone 17" or "android:*"
	Script  string   // file name of the script that starts it, if any
	Dir     string   // folder it runs in, "" if unknown
	Small   bool     // a few test files named one by one
	Parts   []Part   // every build the command runs, in order
}

// Part is one build of a command that may run several.
type Part struct{ Kind, Label string }

// Classify reports whether a shell command line starts a heavy build, and which
// devices that build will use.
func Classify(command string) (Job, bool) { return ClassifyIn("", command) }

// classifySegment looks at one simple command (no ;, &&, | and so on). It returns
// the kind of build, the words from the build tool on, and the environment set
// in front of it.
func classifySegment(seg []string) (string, []string, map[string]string) {
	env := map[string]string{}
	words, script := stripPrefixes(seg, env)
	if len(words) == 0 {
		return "", nil, nil
	}
	if script && heavyScript(words) {
		return "script", withoutAssignments(seg), env
	}
	head := filepath.Base(words[0])
	args := words[1:]
	if kind := otherKind(head, args); kind != "" {
		return kind, words, env
	}
	switch head {
	case "xcodebuild":
		if hasAny(args, xcodebuildQuickFlags) {
			return "", nil, nil
		}
		return "ios", words, env
	case "gradlew", "gradle":
		if len(tasks(args)) == 0 || hasAny(args, gradleQuickFlags) {
			return "", nil, nil
		}
		return "android", words, env
	case "swift":
		if len(args) > 0 && (args[0] == "build" || args[0] == "test") {
			return "swift", words, env
		}
	case "flutter":
		if sub := firstPlain(args); sub == "build" || sub == "run" || sub == "drive" {
			return "flutter", words, env
		}
	case "fastlane":
		if len(args) > 0 && !fastlaneQuick[args[0]] {
			return "fastlane", words, env
		}
	case "react-native":
		switch firstPlain(args) {
		case "run-ios", "run-android", "build-ios", "build-android":
			return "react-native", words, env
		}
	case "expo":
		switch firstPlain(args) {
		case "run:ios", "run:android":
			return "expo", words, env
		}
	}
	return "", nil, nil
}

var xcodebuildQuickFlags = []string{
	"-version", "-list", "-showsdks", "-showdestinations", "-showBuildSettings",
	"-showTestPlans", "-help", "-usage", "-checkFirstLaunchStatus", "-runFirstLaunch",
	"-showComponent", "-license",
}

var gradleQuickFlags = []string{"--stop", "--status", "--version", "-v", "--help", "-h", "-?"}

var fastlaneQuick = map[string]bool{
	"lanes": true, "list": true, "env": true, "help": true, "--help": true, "-h": true,
	"--version": true, "-v": true, "init": true, "actions": true, "action": true,
	"docs": true, "search_plugins": true, "add_plugin": true, "install_plugins": true,
	"update_plugins": true, "update_fastlane": true,
	// These only talk to a store or to Apple.
	"deliver": true, "supply": true, "pilot": true, "precheck": true, "produce": true,
	"match": true, "cert": true, "sigh": true, "pem": true,
	"upload_to_app_store": true, "upload_to_testflight": true, "upload_to_play_store": true,
}

// stripPrefixes drops what runs in front of the real command: variable
// assignments (kept in env) and wrappers such as time, nice, env, npx or xcrun.
// script reports that the first word left is a package.json script name, as in
// "npm run build" or "yarn test".
func stripPrefixes(words []string, env map[string]string) (rest []string, script bool) {
	for len(words) > 0 {
		w := words[0]
		if name, value, ok := assignment(w); ok {
			env[name] = value
			words = words[1:]
			continue
		}
		switch filepath.Base(w) {
		case "time", "command", "exec", "caffeinate", "xcrun", "npx", "bunx", "pnpx", "env":
			words = skipFlags(words[1:])
		case "nice":
			words = words[1:]
			if len(words) > 1 && words[0] == "-n" {
				words = words[2:]
			}
			words = skipFlags(words)
		case "nohup":
			words = words[1:]
		case "timeout", "gtimeout":
			for words = words[1:]; len(words) > 1 && strings.HasPrefix(words[0], "-"); words = words[1:] {
				if words[0] == "-k" || words[0] == "-s" {
					words = words[1:]
				}
			}
			if len(words) > 0 {
				words = words[1:] // how long
			}
		case "perl": // macOS has no timeout: perl -e 'alarm 600; exec @ARGV' CMD
			if len(words) < 4 || words[1] != "-e" || !strings.Contains(words[2], "exec @ARGV") {
				return words, false
			}
			words = words[3:]
		case "arch":
			words = skipFlags(words[1:])
		case "bundle", "uv", "poetry":
			words = words[1:]
			if len(words) > 0 && (words[0] == "exec" || words[0] == "run") {
				words = skipFlags(words[1:])
			}
		case "pnpm", "yarn", "npm", "bun":
			pm := filepath.Base(w)
			if words = pmFlags(words[1:]); len(words) == 0 {
				return words, false
			}
			switch words[0] {
			case "exec", "dlx", "x":
				words = skipFlags(words[1:])
			case "run", "run-script":
				return pmFlags(words[1:]), true
			case "test":
				if pm == "bun" {
					// bun's own test runner, not a script.
					return append([]string{"bun"}, words...), false
				}
				return words, true
			default:
				return words, true
			}
		default:
			return words, false
		}
	}
	return words, false
}

// pmFlags skips a package manager's own flags. A watch flag there (bun --watch
// test) makes the whole command long-running, so nothing is left to classify.
func pmFlags(words []string) []string {
	rest := skipFlags(words)
	if longRunning(words[:len(words)-len(rest)]) {
		return nil
	}
	return rest
}

func skipFlags(words []string) []string {
	for len(words) > 0 && strings.HasPrefix(words[0], "-") {
		words = words[1:]
	}
	return words
}

func assignment(w string) (string, string, bool) {
	i := strings.IndexByte(w, '=')
	if i <= 0 {
		return "", "", false
	}
	for j, r := range w[:i] {
		if !(r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || j > 0 && r >= '0' && r <= '9') {
			return "", "", false
		}
	}
	return w[:i], w[i+1:], true
}

func devicesFor(kind string, words []string, env map[string]string) []string {
	switch kind {
	case "ios":
		return iosDestinations(words[1:])
	case "android":
		for _, t := range tasks(words[1:]) {
			name := t[strings.LastIndexByte(t, ':')+1:]
			if strings.HasPrefix(name, "connected") || strings.HasPrefix(name, "install") || strings.HasPrefix(name, "uninstall") {
				if serial := env["ANDROID_SERIAL"]; serial != "" {
					return []string{"android:" + serial}
				}
				return []string{"android:*"}
			}
		}
	}
	return nil
}

// iosDestinations lists the devices in xcodebuild's -destination arguments.
func iosDestinations(args []string) []string {
	var out []string
	for _, fields := range destinations(args) {
		if id := fields["id"]; id != "" {
			out = appendUnique(out, "ios:id="+id)
		} else if name := fields["name"]; name != "" {
			out = appendUnique(out, "ios:name="+name)
		}
	}
	return out
}

// destinations reads xcodebuild's -destination arguments, those that name one
// device: platform=iOS Simulator,name=iPhone 17.
func destinations(args []string) []map[string]string {
	var out []map[string]string
	for i := 0; i < len(args); i++ {
		var spec string
		switch {
		case args[i] == "-destination" && i+1 < len(args):
			spec = args[i+1]
			i++
		case strings.HasPrefix(args[i], "-destination="):
			spec = strings.TrimPrefix(args[i], "-destination=")
		default:
			continue
		}
		fields := map[string]string{}
		for _, part := range strings.Split(spec, ",") {
			if k, v, ok := strings.Cut(part, "="); ok {
				fields[strings.TrimSpace(k)] = strings.TrimSpace(v)
			}
		}
		if _, generic := fields["generic/platform"]; !generic {
			out = append(out, fields)
		}
	}
	return out
}

// tasks returns the Gradle arguments that are tasks, not options.
func tasks(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			// Options that take a separate value.
			switch a {
			case "-p", "--project-dir", "-x", "--exclude-task", "-b", "--build-file", "-c", "--settings-file", "-g", "--gradle-user-home", "-I", "--init-script":
				i++
			}
			continue
		}
		out = append(out, a)
	}
	return out
}

func firstPlain(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func hasAny(args []string, flags []string) bool {
	for _, a := range args {
		for _, f := range flags {
			if a == f {
				return true
			}
		}
	}
	return false
}

func label(words []string) string {
	if len(words) > 0 {
		words = append([]string{filepath.Base(words[0])}, words[1:]...)
	}
	s := strings.Join(words, " ")
	if len(s) > 100 {
		s = s[:97] + "..."
	}
	return s
}

func appendUnique(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// splitCommands splits a shell command line into simple commands, each a list of
// words with quotes removed. It understands quotes, backslashes, the operators
// ; & && || | ( ) and newlines, and leaves out redirections (2>&1, > file) and
// here-documents that hold a program in another language; it does not expand
// anything.
func splitCommands(line string) [][]string {
	var (
		cmds  [][]string
		words []string
		cur   strings.Builder
		inTok bool
		skip  bool   // the next word is a redirection's target
		here  bool   // ...and that redirection is <<
		end   string // the line that ends a program in a here-document
	)
	endWord := func() {
		if inTok {
			if skip {
				if here && slices.ContainsFunc(words, otherLanguage) {
					end = strings.TrimPrefix(cur.String(), "-")
				}
				skip, here = false, false
			} else {
				words = append(words, cur.String())
			}
			cur.Reset()
			inTok = false
		}
	}
	endCmd := func() {
		endWord()
		skip, here = false, false
		if len(words) > 0 {
			cmds = append(cmds, words)
			words = nil
		}
	}
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case c == '\'':
			inTok = true
			j := strings.IndexByte(line[i+1:], '\'')
			if j < 0 {
				cur.WriteString(line[i+1:])
				i = len(line)
			} else {
				cur.WriteString(line[i+1 : i+1+j])
				i += j + 1
			}
		case c == '"':
			inTok = true
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' && i+1 < len(line) && strings.IndexByte("\"\\$`", line[i+1]) >= 0 {
					i++
				}
				cur.WriteByte(line[i])
			}
		case c == '\\' && i+1 < len(line):
			inTok = true
			i++
			if line[i] != '\n' {
				cur.WriteByte(line[i])
			}
		case c == ' ' || c == '\t':
			endWord()
		case c == '>' || c == '<':
			// A redirection: the file descriptor right before it (2>), the rest
			// of the operator (>>, >&, >|) and its target (a file, &1) go.
			if inTok && digits(cur.String()) {
				cur.Reset()
				inTok = false
			} else {
				endWord()
			}
			from := i
			for i+1 < len(line) && strings.IndexByte("<>&|", line[i+1]) >= 0 {
				i++
			}
			skip, here = true, line[from:i+1] == "<<"
		case c == '&' && i+1 < len(line) && line[i+1] == '>':
			// &> and &>> send both outputs to a file.
			endWord()
			for i+1 < len(line) && line[i+1] == '>' {
				i++
			}
			skip = true
		case c == ';' || c == '&' || c == '|' || c == '\n' || c == '(' || c == ')':
			endCmd()
			if c == '\n' && end != "" {
				i += hereDocument(line[i+1:], end)
				end = ""
			}
		case c == '#' && !inTok:
			// A comment runs to the end of the line.
			for i < len(line) && line[i] != '\n' {
				i++
			}
			endCmd()
		default:
			inTok = true
			cur.WriteByte(c)
		}
	}
	endCmd()
	return cmds
}

// otherLanguage reports a program that reads code from a here-document, unlike
// a shell, or cat writing a script.
func otherLanguage(word string) bool {
	head := filepath.Base(word)
	return interpreter(head) || head == "ruby" || head == "perl"
}

// hereDocument is the length of a here-document up to its last line, or 0 if
// that line is missing.
func hereDocument(text, end string) int {
	n := 0
	for l := range strings.Lines(text) {
		if strings.Trim(l, "\t\r\n") == end {
			return n + len(strings.TrimRight(l, "\n"))
		}
		n += len(l)
	}
	return 0
}

func digits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}
