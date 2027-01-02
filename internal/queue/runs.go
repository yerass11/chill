package queue

import (
	"time"

	"github.com/yerass11/chill/internal/detect"
)

const (
	// QuietFor is how long a build may do next to nothing before it loses its
	// place: it is stuck, or waits for something that isn't this computer.
	QuietFor = 3 * time.Minute
	// quietRate is "next to nothing", in processors. Measured on an M5 Pro:
	// tests that worked used 0.58 and more, an idle simulator 0.16 at most.
	quietRate = 0.3
	// sample is how long each measurement of that rate is.
	sample = 30 * time.Second
)

// Run is what chill knows about a build that runs now.
type Run struct {
	PID   int           `json:"pid"`
	From  string        `json:"from,omitempty"` // the chat or project it got its turn for
	Seen  time.Time     `json:"seen"`           // the last look at it
	CPU   time.Duration `json:"cpu"`            // its processor time then
	Tree  uint64        `json:"tree"`           // its processes then
	Used  time.Duration `json:"used"`           // processor time in the sample under way
	Of    time.Duration `json:"of"`             // how long that sample is so far
	Quiet time.Duration `json:"quiet"`          // how long it has done next to nothing
}

// look compares a build with what it was at the last look.
func (r *Run) look(now time.Time, w detect.Work) {
	passed, used := now.Sub(r.Seen), w.CPU-r.CPU
	moved := w.Tree != r.Tree // it starts and ends processes: compilers, say
	r.Seen, r.CPU, r.Tree = now, w.CPU, w.Tree
	busy := func(used, of time.Duration) bool { return used.Seconds() >= quietRate*of.Seconds() }
	switch {
	case !w.Known || moved:
		r.Used, r.Of, r.Quiet = 0, 0, 0
		return
	case passed > sample:
		// Nobody looked for a while, or the computer slept: that time says
		// something only if the build worked in it.
		r.Used, r.Of = 0, 0
		if busy(used, passed) {
			r.Quiet = 0
		}
		return
	case passed <= 0:
		return
	}
	r.Of += passed
	if used > 0 { // less than before means that a process ended
		r.Used += used
	}
	if r.Of < sample {
		return
	}
	if busy(r.Used, r.Of) {
		r.Quiet = 0
	} else {
		r.Quiet += r.Of
	}
	r.Used, r.Of = 0, 0
}

// watch brings s.Running up to date with the builds that run now.
func watch(s *State, now time.Time, v View) {
	var runs []Run
	for _, b := range v.Builds {
		r := Run{PID: b.PID, Seen: now, CPU: b.Work.CPU, Tree: b.Work.Tree}
		if old := s.run(b.PID); old != nil {
			r = *old
			r.look(now, b.Work)
		}
		runs = append(runs, r)
	}
	s.Running = runs
}

func (s *State) run(pid int) *Run {
	for i := range s.Running {
		if s.Running[i].PID == pid {
			return &s.Running[i]
		}
	}
	return nil
}

// Stuck reports a build that has done next to nothing for QuietFor.
func Stuck(s *State, pid int) bool {
	r := s.run(pid)
	return r != nil && r.Quiet >= QuietFor
}

// stuckTurn reports a pinned turn whose builds are all stuck.
func stuckTurn(s *State, g Entry, v View) bool {
	inside := 0
	for _, b := range v.Builds {
		if g.Pinned && within(b, g, v) {
			if !Stuck(s, b.PID) {
				return false
			}
			inside++
		}
	}
	return inside > 0
}

// Holder is a build or a turn that others may be waiting for.
type Holder struct {
	PID     int
	Label   string
	Devices []string
	From    string        // the chat or project it runs for, "" if unknown
	For     time.Duration // since it started
	Starts  bool          // it got its turn and hasn't shown up yet
	Stuck   bool          // it takes no place any more
	Small   bool          // nor does this one
}

// Holders lists what runs or is about to, the way chill counts it.
func Holders(s *State, now time.Time, v View) []Holder {
	var out []Holder
	for _, b := range outside(s, v) {
		h := Holder{PID: b.PID, Label: b.Label, Devices: b.Devices, For: b.Age, Stuck: Stuck(s, b.PID), Small: passing(s, b, v)}
		if r := s.run(b.PID); r != nil {
			h.From = r.From
		}
		out = append(out, h)
	}
	for _, g := range s.Granted {
		out = append(out, Holder{PID: g.Owner, Label: g.Label, Devices: g.Devices, From: g.From,
			For: now.Sub(g.Since), Starts: !g.Pinned, Stuck: stuckTurn(s, g, v)})
	}
	return out
}
