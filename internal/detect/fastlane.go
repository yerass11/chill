package detect

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A fastlane lane may build the app or only send texts, pictures and finished
// builds to a store. chill reads the Fastfile to tell them apart. A lane it
// can't read counts as a build.

var (
	blockStart  = regexp.MustCompile(`^(\s*)(?:(?:private_lane|override_lane|lane)\s+:(\w+)|def\s+(?:self\.)?(\w+)|(before_all|after_all|before_each|after_each)\b)`)
	rubyString  = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'`)
	buildAction = regexp.MustCompile(`\b(?:build_app|build_ios_app|build_mac_app|build_android_app|gym|gradle|scan|run_tests|run_ios_tests|xcodebuild|xcbuild|xctool|snapshot|screengrab|capture_screenshots|capture_ios_screenshots|capture_android_screenshots)\b`)
	shellCall   = regexp.MustCompile("\\b(?:sh|system)\\b\\s*[(\\[*\"']|`|%x")
	shellText   = regexp.MustCompile(`\b(?:sh|system)\b\s*\(?\s*\*?\[?\s*["']`)
)

// laneBuilds reports whether "fastlane <args>" may build something.
func (at *place) laneBuilds(args []string) bool {
	lane := args[0]
	if in(lane, "ios", "android", "mac") && len(args) > 1 && !strings.Contains(args[1], ":") {
		lane = args[1]
	}
	if lane == "run" && len(args) > 1 { // one action, without a lane
		return args[1] == "sh" || buildAction.MatchString(args[1])
	}
	if at.dir == "" {
		return true
	}
	var text []byte
	for _, f := range []string{"fastlane/Fastfile", ".fastlane/Fastfile", "Fastfile"} {
		b, err := os.ReadFile(filepath.Join(at.dir, f))
		if err == nil && len(b) <= maxScript {
			text = b
			break
		}
	}
	blocks := rubyBlocks(string(text))
	if len(blocks[lane]) == 0 {
		return true
	}
	seen := map[string]bool{}
	var builds func(name string) bool
	builds = func(name string) bool {
		if seen[name] {
			return false
		}
		seen[name] = true
		for _, line := range blocks[name] {
			if lineBuilds(line) {
				return true
			}
			bare := bareRuby(line)
			for other := range blocks {
				if !seen[other] && mentions(bare, other) && builds(other) {
					return true
				}
			}
		}
		return false
	}
	for _, name := range []string{lane, "before_all", "before_each", "after_all", "after_each"} {
		if builds(name) {
			return true
		}
	}
	return false
}

// rubyBlocks maps each lane and method of a Fastfile to its lines. Two lanes of
// the same name (one per platform) are put together.
func rubyBlocks(text string) map[string][]string {
	blocks := map[string][]string{}
	name, end := "", ""
	for _, line := range strings.Split(text, "\n") {
		if name != "" {
			if strings.TrimRight(line, " \t\r") == end {
				name = ""
			} else {
				blocks[name] = append(blocks[name], line)
			}
			continue
		}
		if m := blockStart.FindStringSubmatch(line); m != nil {
			name, end = m[2]+m[3]+m[4], m[1]+"end"
			blocks[name] = append(blocks[name], "") // known, even when empty
		}
	}
	return blocks
}

// bareRuby is a line of Ruby without its strings and comment.
func bareRuby(line string) string {
	bare := rubyString.ReplaceAllString(line, `""`)
	bare, _, _ = strings.Cut(bare, "#")
	return bare
}

func lineBuilds(line string) bool {
	bare := bareRuby(line)
	if buildAction.MatchString(bare) {
		return true
	}
	if !shellCall.MatchString(bare) {
		return false
	}
	// A shell command: a build, or something whose text isn't all there.
	if !shellText.MatchString(line) {
		return true
	}
	var words []string
	for _, s := range rubyString.FindAllString(line, -1) {
		words = append(words, s[1:len(s)-1])
	}
	if strings.HasPrefix(words[0], "#{") {
		return true
	}
	_, heavy := Classify(strings.Join(words, " "))
	return heavy
}

func mentions(text, name string) bool {
	for rest := text; ; {
		i := strings.Index(rest, name)
		if i < 0 {
			return false
		}
		before, after := i == 0 || !wordByte(rest[i-1]), i+len(name) == len(rest) || !wordByte(rest[i+len(name)])
		if before && after {
			return true
		}
		rest = rest[i+1:]
	}
}

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}
