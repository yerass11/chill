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
	Kind    string    `json:"kind,omitempty"`
	Label   string    `json:"label"`
	Devices []string  `json:"devices,omitempty"`
	From    string    `json:"from,omitempty"`   // the chat or project it is for
	Key     string    `json:"key,omitempty"`    // see JobKey
	Named   bool      `json:"named,omitempty"`  // a few test files named one by one
	Script  string    `json:"script,omitempty"` // file name of the script the build is in
	Kills   []int     `json:"kills,omitempty"`  // builds and turns the command itself stops first
	Since   time.Time `json:"since"`            // when it started waiting, then when it got its turn
	Seen    time.Time `json:"seen,omitzero"`    // when a build last ran in the script
	Known   []int     `json:"known,omitempty"`  // builds and scripts already under Owner when the turn was given
}

// State is what all chill processes share, in one file.
type State struct {
	NextID  int     `json:"next_id"`
	Waiting []Entry `json:"waiting"`
	Granted []Entry `json:"granted"`
	Running []Run   `json:"running,omitempty"`
	Passing []Entry `json:"passing,omitempty"` // small jobs let past the queue
	Begun   []Entry `json:"begun,omitempty"`   // jobs whose time is being taken
	Tickets []Entry `json:"tickets,omitempty"` // commands asked to wait by themselves

	Starting []Starting `json:"starting,omitempty"` // devices being turned on

	Notes `json:"-"`
}

// Notes is what chill remembers between builds. It has a file of its own:
// versions before 0.5 would drop it from the state.
type Notes struct {
	Sizes   map[string]uint64    `json:"sizes,omitempty"`   // the most memory each build was seen to take
	Touched map[string]time.Time `json:"touched,omitempty"` // when agents last used each device
	Took    map[string][]int     `json:"took,omitempty"`    // how many seconds each small job took lately
	Users   map[string]User      `json:"users,omitempty"`   // who last used each device
	Told    map[string]time.Time `json:"told,omitempty"`    // when a chat was last told that its device holds too much
}

// View is what is running on the machine right now.
type View struct {
	Builds       []detect.Build
	Alive        func(pid int) bool
	DescendsFrom func(pid, root int) bool
	Scripts      func(name string, owner int) []int // shells under owner that run the script
	Available    uint64                             // memory new builds can take; 0 if unknown
}

// Add puts a new waiter at the end of the queue and returns its number. One
// that already has a number goes back to its place in line.
func Add(s *State, e Entry) int {
	if e.ID == 0 {
		s.NextID++
		e.ID = s.NextID
	}
	i := slices.IndexFunc(s.Waiting, func(w Entry) bool { return w.ID > e.ID })
	if i < 0 {
		i = len(s.Waiting)
	}
	s.Waiting = slices.Insert(s.Waiting, i, e)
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
	watch(s, now, v)
	keep := func(list []Entry, ttl time.Duration) []Entry {
		return slices.DeleteFunc(list, func(e Entry) bool { return now.Sub(e.Since) > ttl || !v.Alive(e.Owner) })
	}
	s.Passing = keep(s.Passing, SmallFor)
	s.Begun = keep(s.Begun, time.Hour)
	s.Tickets = keep(s.Tickets, TicketTTL)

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
	// Those that aren't part of a pinned turn, nor a small job.
	builds := slices.DeleteFunc(outside(s, v), func(b detect.Build) bool { return passing(s, b, v) })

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
				s.run(b).From = g.From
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

// within reports whether a build runs under the grant's owner, or is it.
func within(b detect.Build, g Entry, v View) bool {
	return b.PID == g.Owner || v.DescendsFrom(b.PID, g.Owner)
}

// outside returns the builds that don't run inside a pinned grant, which
// already counts.
func outside(s *State, v View) []detect.Build {
	var out []detect.Build
	for _, b := range v.Builds {
		if !slices.ContainsFunc(s.Granted, func(g Entry) bool { return g.Pinned && within(b, g, v) }) {
			out = append(out, b)
		}
	}
	return out
}

// Counted returns the builds that take a place of their own: not those inside
// a pinned grant, not small jobs, and not builds that are stuck.
func Counted(s *State, v View) []detect.Build {
	return slices.DeleteFunc(outside(s, v), func(b detect.Build) bool { return passing(s, b, v) || Stuck(s, b.PID) })
}

// Active is how many places are taken: running builds and grants.
func Active(s *State, v View) int {
	n := len(Counted(s, v))
	for _, g := range s.Granted {
		if !stuckTurn(s, g, v) {
			n++
		}
	}
	return n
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
		if w.ID == id && replaces(s, w, limit, v) {
			return true
		}
	}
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

// replaces reports whether a command that first stops a build may start now, in
// the place of that build: "kill 123; xcodebuild test", when a test is stuck. In
// line it would wait for the very build it is going to stop.
func replaces(s *State, w Entry, limit int, v View) bool {
	if len(w.Kills) == 0 {
		return false
	}
	var freed uint64
	left, rest := *s, v
	rest.Builds = nil
	for _, b := range v.Builds {
		if contains(w.Kills, b.PID) {
			freed += b.Bytes
		} else {
			rest.Builds = append(rest.Builds, b)
		}
	}
	left.Granted = nil
	for _, g := range s.Granted {
		builds := func(v View) int {
			n := 0
			for _, b := range v.Builds {
				if within(b, g, v) {
					n++
				}
			}
			return n
		}
		gone := g.Pinned && (contains(w.Kills, g.Owner) || builds(v) > 0 && builds(rest) == 0)
		if !gone {
			left.Granted = append(left.Granted, g)
		}
	}
	if len(rest.Builds) == len(v.Builds) && len(left.Granted) == len(s.Granted) {
		return false // it's gone already
	}
	active := Active(&left, rest)
	if active >= limit || conflicts(w.Devices, busyDevices(&left, rest)) {
		return false
	}
	if v.Available > 0 {
		rest.Available += freed
	}
	return v.Available == 0 || active == 0 || int64(Need(s, w.Label)) <= room(&left, rest)
}

// Grant gives waiter id its turn.
func Grant(s *State, id int, now time.Time, v View) {
	for i, w := range s.Waiting {
		if w.ID != id {
			continue
		}
		w.Since = now
		w.Known = nil
		if w.Pinned && w.Script != "" {
			w.Seen = now
		}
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
