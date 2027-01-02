package detect

import (
	"os"
	"regexp"
	"strings"
)

// Agents keep the ids of their devices in variables and files, and go through
// them in loops. To know which devices a command turns on, it has to be read the
// way a shell would run it, step by step.

const maxLoop = 20 // rounds of one loop; what comes after is left out

// walk visits the simple commands of a text in the order a shell would come to
// them: round by round through loops over a list, and into scripts and other
// shells. words come without the wrappers in front of them, env has the
// variables set there. Nothing is run.
func (at *place) walk(command string, visit func(at *place, words []string, env map[string]string)) {
	at.steps(splitCommands(withoutDocuments(markFiles(command))), visit)
}

func (at *place) steps(segs [][]string, visit func(*place, []string, map[string]string)) {
	for i := 0; i < len(segs); i++ {
		seg := skipKeywords(segs[i])
		if len(seg) > 2 && seg[0] == "for" && seg[2] == "in" {
			end := loopEnd(segs, i)
			for _, value := range at.rounds(seg[1], seg[3:]) {
				at.vars[seg[1]] = value
				at.steps(segs[i+1:end], visit)
			}
			i = end
			continue
		}
		if at.follow(seg) {
			continue
		}
		env := map[string]string{}
		words, packageScript := stripPrefixes(seg, env)
		if packageScript || len(words) == 0 {
			continue
		}
		if text, script := nested(words); text != "" || len(script) > 0 {
			if at.depth >= maxDepth {
				continue
			}
			sub := at.sub()
			if text == "" {
				sub, text = at.open(script, env)
			}
			if sub != nil {
				sub.walk(text, visit)
			}
			continue
		}
		visit(at, words, env)
	}
}

// loopEnd is the index of the "done" of the loop that starts at i.
func loopEnd(segs [][]string, i int) int {
	depth := 0
	for ; i < len(segs); i++ {
		if segs[i][0] == "done" {
			if depth--; depth == 0 {
				return i
			}
			continue
		}
		for _, w := range segs[i] {
			if in(w, "for", "while", "until", "select") {
				depth++
			}
			if !in(w, "do", "then", "else", "elif", "if", "while", "until", "!", "{") {
				break
			}
		}
	}
	return len(segs)
}

// rounds lists the values a loop's variable takes. A list that only the shell
// knows counts as one round with an unknown value.
func (at *place) rounds(name string, words []string) []string {
	var out []string
	for _, w := range words {
		w = at.expand(w)
		if strings.ContainsAny(w, "$`*") {
			return []string{"$" + name}
		}
		out = append(out, strings.Fields(w)...)
	}
	return out[:min(len(out), maxLoop)]
}

const fileMark = "cat:"

var catFile = regexp.MustCompile(`\$\(\s*(?:cat\s+|<\s*)"?([^\s"'()|;&<>{}]+)"?\s*\)`)

// markFiles writes $(cat FILE) as ${cat:FILE}, which stays one word and which
// expand can fill in.
func markFiles(command string) string {
	return catFile.ReplaceAllString(command, "$${"+fileMark+"$1}")
}

// contents is the one word a small file holds. If the file isn't there yet or
// holds more, the result starts with "$": it stays unknown, but two files stay
// two different things.
func (at *place) contents(file string) string {
	unknown := "$" + fileMark + at.expand(file)
	path := at.path(file)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return unknown
	}
	b, err := os.ReadFile(path)
	text := strings.TrimSpace(string(b))
	if err != nil || text == "" || strings.ContainsAny(text, "\n$`") {
		return unknown
	}
	return text
}

var (
	document = regexp.MustCompile(`<<-?\s*\\?['"]?([A-Za-z_][\w-]*)`)
	feeds    = regexp.MustCompile(`(?:^|[\s;&|(/])(?:ba|z|da|k)?sh(?:\s+-\w+)*\s*$`)
)

// withoutDocuments leaves out here-documents, unless a shell reads them: what a
// command writes into a file doesn't run.
func withoutDocuments(command string) string {
	var out strings.Builder
	for rest := command; rest != ""; {
		line, after, more := strings.Cut(rest, "\n")
		out.WriteString(line)
		if more {
			out.WriteByte('\n')
		}
		rest = after
		m := document.FindStringSubmatchIndex(line)
		if m == nil || m[0] > 0 && line[m[0]-1] == '<' || feeds.MatchString(line[:m[0]]) {
			continue
		}
		rest = rest[hereDocument(rest, line[m[2]:m[3]]):]
	}
	return out.String()
}
