// Package memory finds what development tools leave running after builds, and
// how much memory it holds: simulators, emulators, Gradle and Kotlin daemons.
package memory

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

// Kinds of holders.
const (
	Simulator = "iOS simulator"
	Emulator  = "Android emulator"
	Gradle    = "Gradle daemon"
)

// Holder is something left running that holds memory and can be shut down.
type Holder struct {
	Kind      string
	Name      string // simulator UDID, AVD name or Gradle version
	Device    string // as in detect.Build.Devices; empty for Gradle
	Root      int
	Args      string // Root's arguments, to know it's still the same process
	PIDs      []int
	Bytes     uint64
	Idle      bool // Gradle only: it said so in its log
	IdleSince time.Time
}

// Sources is what Find asks the system.
type Sources struct {
	Size     func(pid int) uint64
	Gradle   func(pid int, args string) (idle bool, since time.Time)
	Emulator func(pid int, avd string) string // the serial, or "", when its arguments don't say
}

var simulatorPath = regexp.MustCompile(`/CoreSimulator/Devices/([0-9A-Fa-f-]{36})/`)

// Find lists the holders, biggest first.
func Find(procs []detect.Proc, src Sources) []Holder {
	kids := children(procs)
	var out []Holder
	for _, p := range procs {
		h := Holder{Root: p.PID, Args: p.Args}
		head, _, _ := strings.Cut(p.Args, " ")
		switch f := strings.Fields(p.Args); {
		case head == "launchd_sim":
			m := simulatorPath.FindStringSubmatch(p.Args)
			if m == nil {
				continue
			}
			h.Kind, h.Name, h.Device = Simulator, m[1], "ios:id="+m[1]
		case strings.HasPrefix(filepath.Base(head), "qemu-system-"):
			h.Kind, h.Name = Emulator, avdName(f)
			serial := serialFromArgs(f)
			if serial == "" {
				serial = src.Emulator(p.PID, h.Name)
			}
			if serial != "" {
				h.Device = "android:" + serial
			}
		case filepath.Base(head) == "java" && strings.Contains(p.Args, gradleDaemon+" "):
			h.Kind, h.Name = Gradle, strings.Fields(after(p.Args, gradleDaemon))[0]
			h.Idle, h.IdleSince = src.Gradle(p.PID, p.Args)
		default:
			continue
		}
		h.PIDs = tree(kids, p.PID)
		for _, pid := range h.PIDs {
			h.Bytes += src.Size(pid)
		}
		out = append(out, h)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

const gradleDaemon = "org.gradle.launcher.daemon.bootstrap.GradleDaemon"

func after(s, mark string) string {
	_, rest, _ := strings.Cut(s, mark)
	return rest
}

func avdName(args []string) string {
	for i, a := range args {
		if a == "-avd" && i+1 < len(args) {
			return args[i+1]
		}
		if strings.HasPrefix(a, "@") && len(a) > 1 {
			return a[1:]
		}
	}
	return ""
}

// serialFromArgs reads -port 5580 or -ports 5580,5581.
func serialFromArgs(args []string) string {
	for i, a := range args {
		if (a == "-port" || a == "-ports") && i+1 < len(args) {
			port, _, _ := strings.Cut(args[i+1], ",")
			return "emulator-" + port
		}
	}
	return ""
}

// TreeSize is the memory of a process and everything it started.
func TreeSize(procs []detect.Proc, root int, size func(int) uint64) uint64 {
	var n uint64
	for _, pid := range tree(children(procs), root) {
		n += size(pid)
	}
	return n
}

func children(procs []detect.Proc) map[int][]int {
	kids := map[int][]int{}
	for _, p := range procs {
		kids[p.PPID] = append(kids[p.PPID], p.PID)
	}
	return kids
}

func tree(kids map[int][]int, root int) []int {
	out, seen := []int{root}, map[int]bool{root: true}
	for i := 0; i < len(out); i++ {
		for _, k := range kids[out[i]] {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	return out
}

// Group is a number of processes counted together.
type Group struct {
	Name  string
	Count int // agents: sessions
	Bytes uint64
}

var (
	agentCommand = regexp.MustCompile(`(^|/)(claude|codex|gemini|copilot|opencode|cursor-agent)( |$)`)
	appBundle    = regexp.MustCompile(`^/.*?([^/]+)\.app/`)
)

// Others sums up the rest: AI agents with everything they started, and apps,
// biggest first. Processes under skip (holders and builds) are left out.
func Others(procs []detect.Proc, size func(int) uint64, skip map[int]bool) (Group, []Group) {
	kids := children(procs)
	taken := map[int]bool{}
	for root := range skip {
		for _, pid := range tree(kids, root) {
			taken[pid] = true
		}
	}
	isAgent := map[int]bool{}
	for _, p := range procs {
		// Only the command itself: "sh -c '… /claude …'" isn't an agent.
		command, _, _ := strings.Cut(p.Args, " -")
		if agentCommand.MatchString(command) {
			isAgent[p.PID] = true
		}
	}
	agents := Group{Name: "AI agents"}
	t := detect.NewTree(procs)
	for pid := range isAgent {
		nested := false
		for _, a := range t.Ancestors(pid) {
			nested = nested || isAgent[a]
		}
		if nested || taken[pid] {
			continue
		}
		agents.Count++
		for _, k := range tree(kids, pid) {
			if !taken[k] {
				taken[k] = true
				agents.Bytes += size(k)
			}
		}
	}
	byName := map[string]*Group{}
	for _, p := range procs {
		if taken[p.PID] {
			continue
		}
		m := appBundle.FindStringSubmatch(p.Args)
		if m == nil {
			continue
		}
		g := byName[m[1]]
		if g == nil {
			g = &Group{Name: m[1]}
			byName[m[1]] = g
		}
		g.Count++
		g.Bytes += size(p.PID)
	}
	var apps []Group
	for _, g := range byName {
		apps = append(apps, *g)
	}
	sort.Slice(apps, func(i, j int) bool {
		if apps[i].Bytes != apps[j].Bytes {
			return apps[i].Bytes > apps[j].Bytes
		}
		return apps[i].Name < apps[j].Name
	})
	return agents, apps
}

// GradleState reads whether a Gradle daemon is idle, and since when, from the
// daemon's own log. userHome is its GRADLE_USER_HOME, if set. A daemon whose
// log is missing or doesn't say counts as busy, so it is never stopped.
func GradleState(pid int, args, userHome string) (bool, time.Time) {
	version := strings.Fields(after(args, gradleDaemon) + " ")
	if len(version) == 0 {
		return false, time.Time{}
	}
	homes := []string{userHome}
	if i := strings.Index(args, "/wrapper/dists/"); i >= 0 {
		start := strings.LastIndexAny(args[:i], " :") + 1
		homes = append(homes, args[start:i])
	}
	if h, err := os.UserHomeDir(); err == nil {
		homes = append(homes, filepath.Join(h, ".gradle"))
	}
	for _, h := range homes {
		if h == "" {
			continue
		}
		line := lastLineWith(filepath.Join(h, "daemon", version[0], "daemon-"+strconv.Itoa(pid)+".out.log"), "Marking the daemon as ")
		if line == "" {
			continue
		}
		stamp, _, _ := strings.Cut(line, " ")
		at, err := time.Parse("2006-01-02T15:04:05.000-0700", stamp)
		return err == nil && strings.Contains(line, "Marking the daemon as idle"), at
	}
	return false, time.Time{}
}

// lastLineWith returns the last line of a file that contains mark, reading
// backwards: Gradle's logs can be long.
func lastLineWith(path, mark string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	end, err := f.Seek(0, 2)
	if err != nil {
		return ""
	}
	const chunk = 256 << 10
	var tail []byte // the start of the part already read: a line may span two parts
	for end > 0 {
		n := int64(chunk)
		if n > end {
			n = end
		}
		end -= n
		buf := make([]byte, n)
		if _, err := f.ReadAt(buf, end); err != nil {
			return ""
		}
		buf = append(buf, tail...)
		if i := bytes.LastIndex(buf, []byte(mark)); i >= 0 {
			start := bytes.LastIndexByte(buf[:i], '\n') + 1
			if start > 0 || end == 0 {
				line, _, _ := bytes.Cut(buf[start:], []byte("\n"))
				return string(line)
			}
		}
		tail = buf
		if len(tail) > 4<<10 {
			tail = tail[:4<<10]
		}
	}
	return ""
}
