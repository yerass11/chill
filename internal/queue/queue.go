// Package queue decides which build may start: one queue shared by every agent,
// terminal and script on the machine.
//
// chill doesn't track builds itself. It looks at the processes that run: a
// waiter gets a short-lived grant, and once its build shows up as a process,
// the process is what counts. So builds that are interrupted, killed or moved
// to the background never leave a stale turn behind.
package queue

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/system"
)

// GrantTTL is how long a grant waits for its build to show up. It covers the
// time the agent's own permission prompt may take.
const GrantTTL = 2 * time.Minute

// ScriptIdle is how long a script keeps its turn without a build: it may have
// moved on to showing logs or running a server.
const ScriptIdle = 10 * time.Minute

// Machine is what Limit needs to know about the computer.
type Machine = system.Machine

// Entry is a command waiting for its turn, or one that got it.
type Entry struct {
	ID      int       `json:"id"`
	PID     int       `json:"pid"`              // the process that waits (a hook or chill run)
	Owner   int       `json:"owner"`            // the process the build will run under (the agent, or chill run)
	Pinned  bool      `json:"pinned,omitempty"` // the turn lasts as long as Owner lives (chill run)
	Label   string    `json:"label"`
	Devices []string  `json:"devices,omitempty"`
	Script  string    `json:"script,omitempty"` // file name of the script the build is in
	Since   time.Time `json:"since"`            // when it started waiting, then when it got its turn
	Seen    time.Time `json:"seen,omitzero"`    // when a build last ran in the script
	Known   []int     `json:"known,omitempty"`  // builds and scripts already under Owner when the turn was given
}

// State is what all chill processes share, in one file.
type State struct {
	NextID  int     `json:"next_id"`
	Waiting []Entry `json:"waiting"`
	Granted []Entry `json:"granted"`

	Notes `json:"-"`
}

// Notes is what chill remembers between builds. It has a file of its own:
// versions before 0.5 would drop it from the state.
type Notes struct {
	Sizes   map[string]uint64    `json:"sizes,omitempty"`   // the most memory each build was seen to take
	Touched map[string]time.Time `json:"touched,omitempty"` // when agents last used each device
}

// View is what is running on the machine right now.
type View struct {
	Builds       []detect.Build
	Alive        func(pid int) bool
	DescendsFrom func(pid, root int) bool
	Scripts      func(name string, owner int) []int // shells under owner that run the script
	Available    uint64                             // memory new builds can take; 0 if unknown
}

// Add puts a new waiter at the end of the queue and returns its number.
func Add(s *State, e Entry) int {
	s.NextID++
	e.ID = s.NextID
	s.Waiting = append(s.Waiting, e)
	return e.ID
}

// Remove takes an entry out of the queue, waiting or granted.
func Remove(s *State, id int) {
	s.Waiting = without(s.Waiting, id)
	s.Granted = without(s.Granted, id)
}

// Prune drops waiters whose process is gone, and grants that are used up,
// expired or whose owner is gone.
func Prune(s *State, now time.Time, v View) {
	var waiting []Entry
	for _, w := range s.Waiting {
		if v.Alive(w.PID) {
			waiting = append(waiting, w)
		}
	}
	s.Waiting = waiting

	// A script holds its turn itself, from its start to its end: it may work for
	// minutes before its build, and start several.
	for i := range s.Granted {
		g := &s.Granted[i]
		if g.Script == "" {
			continue
		}
		if !g.Pinned {
			if pid := newScript(*g, s, v); pid > 0 {
				g.Owner, g.Pinned, g.Seen = pid, true, now
			}
		}
		if g.Pinned && slices.ContainsFunc(v.Builds, func(b detect.Build) bool { return v.DescendsFrom(b.PID, g.Owner) }) {
			g.Seen = now
		}
	}
	builds := Counted(s, v) // those that aren't part of a pinned turn

	// Grants are kept oldest first. Each new build uses up one grant of its
	// owner, the oldest: one agent may hold several grants at once.
	var granted []Entry
	var used []int // builds that used up a grant in this pass
	for _, g := range s.Granted {
		if !v.Alive(g.Owner) {
			continue
		}
		if g.Pinned && g.Script != "" && now.Sub(g.Seen) > ScriptIdle {
			continue
		}
		if !g.Pinned {
			if now.Sub(g.Since) > GrantTTL {
				continue
			}
			if b, ok := newBuild(g, v, builds, used); ok {
				used = append(used, b)
				continue
			}
		}
		granted = append(granted, g)
	}
	// A build that used up a grant is that grant's: the owner's other grants
	// must never take it for their own build in a later pass.
	for i := range granted {
		for _, b := range used {
			if v.DescendsFrom(b, granted[i].Owner) && !contains(granted[i].Known, b) {
				granted[i].Known = append(granted[i].Known, b)
			}
		}
	}
	s.Granted = granted
}

// Done gives back a turn whose command has ended: its build will never show
// up now, so the turn shouldn't hold a place until it expires. It frees the
// owner's oldest turn for that command. Pinned turns (chill run) end with
// their owner instead.
func Done(s *State, owner int, label string) {
	for i, g := range s.Granted {
		if g.Owner == owner && g.Label == label && !g.Pinned {
			s.Granted = append(s.Granted[:i], s.Granted[i+1:]...)
			return
		}
	}
}

// newBuild finds a build under the grant's owner that wasn't there at grant
// time and hasn't used up another grant.
func newBuild(g Entry, v View, builds []detect.Build, used []int) (int, bool) {
	for _, b := range builds {
		if v.DescendsFrom(b.PID, g.Owner) && !contains(g.Known, b.PID) && !contains(used, b.PID) {
			return b.PID, true
		}
	}
	return 0, false
}

// newScript finds the shell that runs the grant's script: one that wasn't there
// at grant time and holds no other turn.
func newScript(g Entry, s *State, v View) int {
	if v.Scripts == nil {
		return 0
	}
	for _, pid := range v.Scripts(g.Script, g.Owner) {
		held := slices.ContainsFunc(s.Granted, func(o Entry) bool { return o.Pinned && o.Owner == pid })
		if !held && !contains(g.Known, pid) {
			return pid
		}
	}
	return 0
}

// Counted returns the builds that take a place of their own: all but those
// running inside a pinned grant, which already counts.
func Counted(s *State, v View) []detect.Build {
	var out []detect.Build
	for _, b := range v.Builds {
		inside := false
		for _, g := range s.Granted {
			if g.Pinned && (b.PID == g.Owner || v.DescendsFrom(b.PID, g.Owner)) {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, b)
		}
	}
	return out
}

// Active is how many places are taken: running builds and grants.
func Active(s *State, v View) int {
	return len(Counted(s, v)) + len(s.Granted)
}

// busyDevices lists the devices that builds and grants are using.
func busyDevices(s *State, v View) map[string]bool {
	busy := map[string]bool{}
	for _, b := range v.Builds {
		for _, d := range b.Devices {
			busy[d] = true
		}
	}
	for _, g := range s.Granted {
		for _, d := range g.Devices {
			busy[d] = true
		}
	}
	return busy
}

// CanStart reports whether waiter id may start now. Waiters go first come,
// first served; one that waits for a busy device lets those behind it pass.
// One that waits for memory doesn't: smaller builds would keep it waiting.
func CanStart(s *State, id, limit int, v View) bool {
	active := Active(s, v)
	free := limit - active
	left := room(s, v)
	busy := busyDevices(s, v)
	for _, w := range s.Waiting {
		if conflicts(w.Devices, busy) {
			if w.ID == id {
				return false
			}
			continue
		}
		if free <= 0 {
			return false
		}
		// One build may always run; more only while they fit in memory.
		need := int64(Need(s, w.Label))
		if v.Available > 0 && active > 0 && need > left {
			return false
		}
		if w.ID == id {
			return true
		}
		free--
		active++
		left -= need
		for _, d := range w.Devices {
			busy[d] = true
		}
	}
	return false
}

// Grant gives waiter id its turn.
func Grant(s *State, id int, now time.Time, v View) {
	for i, w := range s.Waiting {
		if w.ID != id {
			continue
		}
		w.Since = now
		w.Known = nil
		for _, b := range v.Builds {
			if v.DescendsFrom(b.PID, w.Owner) {
				w.Known = append(w.Known, b.PID)
			}
		}
		if w.Script != "" && v.Scripts != nil {
			w.Known = append(w.Known, v.Scripts(w.Script, w.Owner)...)
		}
		s.Waiting = append(s.Waiting[:i], s.Waiting[i+1:]...)
		s.Granted = append(s.Granted, w)
		return
	}
}

// Position is the waiter's place in the queue, from 1, or 0 if it isn't waiting.
func Position(s *State, id int) int {
	for i, w := range s.Waiting {
		if w.ID == id {
			return i + 1
		}
	}
	return 0
}

// conflicts reports whether any of the wanted devices is busy. "android:*"
// (every Android device) conflicts with any Android device, both ways.
func conflicts(want []string, busy map[string]bool) bool {
	for _, d := range want {
		if busy[d] {
			return true
		}
		if strings.HasPrefix(d, "android:") {
			if d == "android:*" {
				for b := range busy {
					if strings.HasPrefix(b, "android:") {
						return true
					}
				}
			} else if busy["android:*"] {
				return true
			}
		}
	}
	return false
}

// Limit is how many builds may run at once on this machine, and why.
func Limit(m Machine, override int) (int, string) {
	if override > 0 {
		return override, "set by CHILL_MAX"
	}
	gb := int(m.MemoryBytes >> 30)
	n, why := 2, "default"
	if gb > 0 {
		n = gb / 12
		if n < 1 {
			n = 1
		}
		if n > 4 {
			n = 4
		}
		why = fmt.Sprintf("%d GB of memory", gb)
	}
	switch {
	case m.Heat >= 2:
		return 1, "the Mac is hot"
	case m.FreePercent >= 0 && m.FreePercent < 15:
		return 1, "memory is low"
	case m.Heat == 1 && n > 1:
		return n - 1, "the Mac is warm"
	}
	return n, why
}

func without(list []Entry, id int) []Entry {
	var out []Entry
	for _, e := range list {
		if e.ID != id {
			out = append(out, e)
		}
	}
	return out
}

func contains(list []int, x int) bool {
	for _, y := range list {
		if y == x {
			return true
		}
	}
	return false
}
