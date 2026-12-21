package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"
	"github.com/yerass11/chill/internal/system"
)

const (
	recentUse  = 15 * time.Minute // a device an agent used this recently is in use
	gradleRest = time.Minute      // agents often build again right away
)

// inUse says why a holder must stay, or "" when it can be shut down. all skips
// the check for recent use by agents, never the one for builds.
func inUse(h memory.Holder, hs []memory.Holder, s *queue.State, v queue.View, all bool, now time.Time) string {
	var labels []string
	var devices []string
	for _, b := range v.Builds {
		labels = append(labels, b.Label)
		devices = append(devices, b.Devices...)
	}
	for _, g := range s.Granted {
		labels = append(labels, g.Label)
		devices = append(devices, g.Devices...)
	}
	if h.Kind == memory.Gradle {
		if !h.Idle {
			return "it is building"
		}
		// Daemons can share a Kotlin daemon, so none stops while another works.
		for _, o := range hs {
			if o.Kind == memory.Gradle && !o.Idle {
				return "another Gradle daemon is building"
			}
		}
		for _, l := range labels {
			if strings.HasPrefix(l, "gradle") {
				return "a Gradle build is starting"
			}
		}
		if now.Sub(h.IdleSince) < gradleRest {
			return "it built something a moment ago"
		}
		return ""
	}
	for _, d := range devices {
		if d == h.Device || d == "android:*" && h.Kind == memory.Emulator {
			return "a build uses it"
		}
	}
	if h.Device == "" {
		return "chill can't tell its serial number"
	}
	if at, ok := queue.LastTouch(s, h.Device); ok && !all && now.Sub(at) < recentUse {
		return "an agent used it " + ago(now.Sub(at)) + " ago"
	}
	return ""
}

func (l *looker) holderName(h memory.Holder) string {
	switch h.Kind {
	case memory.Simulator:
		return l.nameOf(h.Device)
	case memory.Emulator:
		if h.Name != "" {
			return h.Name
		}
		return strings.TrimPrefix(h.Device, "android:")
	}
	return h.Name
}

// cmdMemory is plain "chill": what holds memory, and what can be given back.
func cmdMemory() int {
	l := &looker{}
	v, m := l.look()
	s, err := store().Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "chill:", err)
		return 1
	}
	now := time.Now()
	queue.Prune(&s, now, v)

	head := "chill " + version
	if m.MemoryBytes > 0 {
		head += fmt.Sprintf(" · %d GB of memory", m.MemoryBytes>>30)
	}
	if m.Available > 0 {
		head += " · " + size(m.Available) + " free"
	}
	if m.Swap > 100<<20 {
		head += " · " + size(m.Swap) + " in swap"
	}
	fmt.Println(head)

	skip := map[int]bool{}
	var free uint64
	var rows [][3]string
	hs := l.holders()
	for _, h := range hs {
		skip[h.Root] = true
		why := inUse(h, hs, &s, v, false, now)
		if why == "" {
			free += h.Bytes
			why = "no build uses it"
			if h.Kind == memory.Gradle {
				why = "idle for " + ago(now.Sub(h.IdleSince))
			}
		}
		rows = append(rows, [3]string{h.Kind + "  " + l.holderName(h), size(h.Bytes), why})
	}
	table("Left running by your tools", rows)

	rows = nil
	for _, b := range v.Builds {
		skip[b.PID] = true
		rows = append(rows, [3]string{b.Label, size(b.Bytes), ""})
	}
	table("Building now", rows)

	agents, apps := memory.Others(l.procs, system.Memory, skip)
	rows = nil
	if agents.Count > 0 {
		rows = append(rows, [3]string{fmt.Sprintf("AI agents, %d %s", agents.Count, plural(agents.Count, "session", "sessions")), size(agents.Bytes), "with their MCP servers"})
	}
	for i, a := range apps {
		if i == 5 || a.Bytes < 300<<20 {
			break
		}
		rows = append(rows, [3]string{a.Name, size(a.Bytes), ""})
	}
	table("Everything else", rows)

	if free > 0 {
		fmt.Printf("\nchill tidy gives back up to %s.\n", size(free))
	} else {
		fmt.Println("\nNothing to give back right now.")
	}
	return 0
}

func table(title string, rows [][3]string) {
	if len(rows) == 0 {
		return
	}
	width := 0
	for _, r := range rows {
		if n := len([]rune(short(r[0]))); n > width {
			width = n
		}
	}
	fmt.Printf("\n%s:\n", title)
	for _, r := range rows {
		name := short(r[0])
		line := "  " + name + strings.Repeat(" ", width-len([]rune(name))) + fmt.Sprintf("  %8s", r[1])
		if r[2] != "" {
			line += "  " + r[2]
		}
		fmt.Println(line)
	}
}

func short(s string) string {
	if r := []rune(s); len(r) > 48 {
		return string(r[:47]) + "…"
	}
	return s
}

func size(b uint64) string {
	if b < 1<<30 {
		return fmt.Sprintf("%d MB", b>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(b)/(1<<30))
}

// ago writes a duration the way people say it: 40s, 6m, 3h, 2d.
func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// touch notes the devices an agent's command works with, so that chill tidy
// keeps them.
func touch(command string) {
	devices := detect.DeviceUse(command)
	if len(devices) == 0 {
		return
	}
	_ = store().Update(func(s *queue.State) error {
		queue.Touch(s, devices, time.Now())
		return nil
	})
}
