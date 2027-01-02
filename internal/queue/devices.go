package queue

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

// A simulator or an emulator holds 2 GB and more for as long as it is on, build
// or no build. So only some may be on at once, and a command that would turn on
// one more is refused. Waiting in line wouldn't help: nobody turns them off.

const (
	// StartingFor is how long a device that a command turns on counts before it
	// shows up in the process list.
	StartingFor = 2 * time.Minute
	// settleFor is how long it still counts once that command has ended.
	settleFor = 10 * time.Second
)

// Starting is a device that a command is turning on.
type Starting struct {
	Device string    `json:"device"`
	Owner  int       `json:"owner"`
	Until  time.Time `json:"until"`
	Before []string  `json:"before,omitempty"` // those on by then, when its name is unknown
}

// User is who used a device last.
type User struct {
	Session    string `json:"session,omitempty"`
	Transcript string `json:"transcript,omitempty"`
	Dir        string `json:"dir,omitempty"`
}

// DeviceLimit is how many simulators and emulators may be on at once: one per
// 12 GB of memory, but at least two. set is CHILL_MAX_DEVICES; 0 is no limit.
func DeviceLimit(m Machine, set string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(set)); err == nil && n >= 0 {
		return n
	}
	return max(2, int(m.MemoryBytes>>30)/12)
}

// On lists the devices that are on or about to be. running are those in the
// process list.
func On(s *State, running []string, now time.Time) []string {
	on := slices.Clone(running)
	var claimed []string
	s.Starting = slices.DeleteFunc(s.Starting, func(st Starting) bool {
		if now.After(st.Until) || slices.Contains(running, st.Device) {
			claimed = append(claimed, st.Device)
			return true
		}
		return false
	})
	s.Starting = slices.DeleteFunc(s.Starting, func(st Starting) bool {
		if !detect.Unknown(st.Device) {
			return false
		}
		// One that wasn't there before is the one it turned on.
		i := slices.IndexFunc(running, func(d string) bool {
			return samePlatform(d, st.Device) && !slices.Contains(st.Before, d) && !slices.Contains(claimed, d)
		})
		if i >= 0 {
			claimed = append(claimed, running[i])
		}
		return i >= 0
	})
	for _, st := range s.Starting {
		if !slices.Contains(on, st.Device) {
			on = append(on, st.Device)
		}
	}
	return on
}

// TurnOn decides whether a command may turn on its devices, and if so counts
// them from now on. A limit of 0 is none.
func TurnOn(s *State, owner int, running []string, switches []detect.Switch, limit int, now time.Time) bool {
	on := On(s, running, now)
	gone := 0 // turned off, but nobody can tell which
	var added []string
	for _, sw := range switches {
		d := sw.Device
		all := strings.HasSuffix(d, ":*")
		if !sw.On {
			before := len(on)
			on = slices.DeleteFunc(on, func(o string) bool { return o == d || all && samePlatform(o, d) })
			if len(on) == before && detect.Unknown(d) {
				gone++
			}
			continue
		}
		if sw.Guess || slices.Contains(on, d) {
			continue
		}
		if all {
			if slices.ContainsFunc(on, func(o string) bool { return samePlatform(o, d) }) {
				continue
			}
			d = strings.TrimSuffix(d, "*") + "?last"
		}
		on, added = append(on, d), append(added, d)
		if limit > 0 && len(on)-gone > limit {
			return false
		}
	}
	for _, d := range added {
		st := Starting{Device: d, Owner: owner, Until: now.Add(StartingFor)}
		if detect.Unknown(d) {
			st.Before = running
		}
		s.Starting = append(s.Starting, st)
	}
	return true
}

// Settled notes that the command that turned on devices has ended: they show up
// any moment now, or never.
func Settled(s *State, owner int, now time.Time) {
	for i := range s.Starting {
		if st := &s.Starting[i]; st.Owner == owner && st.Until.After(now.Add(settleFor)) {
			st.Until = now.Add(settleFor)
		}
	}
}

// Use is Touch that also remembers who used the devices.
func Use(s *State, devices []string, who User, now time.Time) {
	Touch(s, devices, now)
	for _, d := range devices {
		if s.Users == nil {
			s.Users = map[string]User{}
		}
		s.Users[d] = who
	}
	for d := range s.Users {
		if _, ok := s.Touched[d]; !ok {
			delete(s.Users, d)
		}
	}
}

func samePlatform(a, b string) bool {
	pa, _, _ := strings.Cut(a, ":")
	pb, _, _ := strings.Cut(b, ":")
	return pa == pb
}
