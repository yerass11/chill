package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"
)

const (
	// swollen is what a simulator holds when something in it has grown: a fresh
	// one takes 2 to 3 GB. Emulators get a fixed amount of memory.
	swollen  = 6 << 30
	tellOnce = 30 * time.Minute // how often a chat hears about the same one
)

func deviceLimit(m queue.Machine) int { return queue.DeviceLimit(m, os.Getenv("CHILL_MAX_DEVICES")) }

// running lists the simulators and emulators in the process list, under the
// names that detect.Switch uses, without the processes in stopped.
func (l *looker) running(stopped []int) ([]string, []memory.Holder) {
	var ids []string
	var on []memory.Holder
	for _, h := range l.holders() {
		if h.Kind == memory.Gradle || slices.Contains(stopped, h.Root) {
			continue
		}
		id := h.Device
		if h.Kind == memory.Emulator && h.Name != "" {
			id = "android:avd=" + h.Name
		}
		ids, on = append(ids, id), append(on, h)
	}
	return ids, on
}

// switches names the devices the way running does, and leaves out what isn't a
// simulator of this computer.
func (l *looker) switches(list []detect.Switch, ids []string, on []memory.Holder) []detect.Switch {
	var out []detect.Switch
	for _, sw := range list {
		if strings.HasPrefix(sw.Device, "ios:name=") {
			sw.Device = l.canon([]string{sw.Device})[0]
		}
		if i := slices.IndexFunc(on, func(h memory.Holder) bool { return h.Device != "" && h.Device == sw.Device }); i >= 0 {
			sw.Device = ids[i]
		} else if udid, ok := strings.CutPrefix(sw.Device, "ios:id="); ok && sw.On {
			l.load()
			if len(l.sims) > 0 && !slices.ContainsFunc(l.sims, func(s simulator) bool { return s.UDID == udid }) {
				continue
			}
		}
		out = append(out, sw)
	}
	return out
}

// tooMany says why a command may not turn on its devices, or "" when it may.
// With count, they count as on from now.
func (l *looker) tooMany(c call, list []detect.Switch, stops detect.Stopped, count bool) string {
	if len(list) == 0 || !c.canRefuse() {
		return ""
	}
	v, m := l.look()
	limit := deviceLimit(m)
	if limit == 0 {
		return ""
	}
	ids, on := l.running(l.stopped(stops))
	list = l.switches(list, ids, on)
	now, owner, text := time.Now(), agent(), ""
	_ = store().Update(func(s *queue.State) error {
		queue.Prune(s, now, v)
		starting := slices.Clone(s.Starting)
		if !queue.TurnOn(s, owner, ids, list, limit, now) {
			text = l.refusal(c, s, v, m, list, on, len(queue.On(s, ids, now))-len(ids), now)
		} else if !count {
			s.Starting = starting
		}
		return nil
	})
	return text
}

// refusal tells an agent why its command didn't run and what it can do.
func (l *looker) refusal(c call, s *queue.State, v queue.View, m queue.Machine, list []detect.Switch, on []memory.Holder, starting int, now time.Time) string {
	why := fmt.Sprintf("%d GB of memory", m.MemoryBytes>>30)
	if os.Getenv("CHILL_MAX_DEVICES") != "" {
		why = "set by CHILL_MAX_DEVICES"
	}
	limit := deviceLimit(m)
	var b strings.Builder
	fmt.Fprintf(&b, "chill: this was not run. With it, more than %d %s would be on, and that is the most for this computer (%s).", limit, plural(limit, "simulator or emulator", "simulators and emulators"), why)
	if len(on)+starting == 0 {
		fmt.Fprintf(&b, " None is on now: turn on %d at most.", limit)
		return b.String()
	}
	b.WriteString(" On now:")
	hs := l.holders()
	for _, h := range on {
		fmt.Fprintf(&b, "\n- %s, %s, ", l.holderName(h), size(h.Bytes))
		user, known := s.Users[h.Device]
		used := inUse(h, hs, s, v, false, now)
		switch {
		case known && user.Session != "" && user.Session == c.Session:
			b.WriteString("yours. To turn it off: " + turnOff(h))
		case used == "":
			b.WriteString("nothing has used it lately. Unless the user is looking at it, you may turn it off: " + turnOff(h))
		default:
			b.WriteString(used)
			if who := userName(user); who != "" {
				b.WriteString(" (" + who + ")")
			}
		}
	}
	if starting > 0 {
		fmt.Fprintf(&b, "\n- %d more starting right now", starting)
	}
	if slices.ContainsFunc(list, func(sw detect.Switch) bool { return sw.On && detect.Unknown(sw.Device) }) && len(on) > 0 {
		b.WriteString("\nIf the one you need is in this list, it is on already: leave out the part that turns it on.")
	}
	b.WriteString("\nUse one of yours, or turn off one that is free and run this again. Leave those of other chats alone: if none is free, go on with other work and try later.")
	return b.String()
}

func turnOff(h memory.Holder) string {
	if h.Kind == memory.Emulator {
		return "adb -s " + strings.TrimPrefix(h.Device, "android:") + " emu kill"
	}
	return "xcrun simctl shutdown " + strings.TrimPrefix(h.Device, "ios:id=")
}

// grown finds a simulator of this chat that holds far more than it should, and
// says so, once in a while.
func (l *looker) grown(c call, s *queue.State, hs []memory.Holder, now time.Time) string {
	for _, h := range hs {
		if h.Kind != memory.Simulator || h.Bytes < swollen || c.Session == "" || s.Users[h.Device].Session != c.Session {
			continue
		}
		if at, ok := s.Told[h.Device]; ok && now.Sub(at) < tellOnce {
			continue
		}
		if s.Told == nil {
			s.Told = map[string]time.Time{}
		}
		for d, at := range s.Told {
			if now.Sub(at) > tellOnce {
				delete(s.Told, d)
			}
		}
		s.Told[h.Device] = now
		udid := strings.TrimPrefix(h.Device, "ios:id=")
		return fmt.Sprintf("chill: the simulator %s holds %s of memory, a fresh one takes 2 to 3 GB. "+
			"At the next pause in your work with it, restart it: xcrun simctl shutdown %s; xcrun simctl boot %s. Its apps and their data stay.",
			l.holderName(h), size(h.Bytes), udid, udid)
	}
	return ""
}

// used notes the devices a call works with and who works with them. It returns
// what this chat should know about one of them, if anything.
func (l *looker) used(c call, devices []string) string {
	if len(devices) == 0 {
		return ""
	}
	devices = l.canon(devices)
	var hs []memory.Holder
	if c.claude() {
		l.look()
		hs = l.holders()
	}
	text := ""
	_ = store().Update(func(s *queue.State) error {
		now := time.Now()
		queue.Use(s, devices, queue.User{Session: c.Session, Transcript: c.Transcript, Dir: c.dir()}, now)
		text = l.grown(c, s, hs, now)
		return nil
	})
	return text
}

// cmdPanel checks a call of the simulator panel in the Claude app, which turns
// simulators on without a shell command.
func cmdPanel(c call) int {
	l := &looker{}
	name := c.ToolInput.Device
	if name == "" {
		name = c.ToolInput.UDID
	}
	device := detect.Simulator(name)
	switch c.ToolInput.Action {
	case "attach", "launch":
		if why := l.tooMany(c, []detect.Switch{{Device: device, On: true}}, detect.Stopped{}, true); why != "" {
			return refuse(c, why)
		}
	}
	devices := []string{device}
	if name == "" {
		devices = l.mine(c)
	}
	if text := l.used(c, devices); text != "" {
		say(text)
	}
	return 0
}

// mine lists the simulators this chat used last: the panel goes on with those
// when it isn't told which.
func (l *looker) mine(c call) []string {
	s, _ := store().Load()
	var out []string
	for d, u := range s.Users {
		if c.Session != "" && u.Session == c.Session && strings.HasPrefix(d, "ios:id=") {
			out = append(out, d)
		}
	}
	return out
}

// stillTooMany tells a chat after its command that too many devices are on:
// some ways to turn them on can't be seen beforehand.
func (l *looker) stillTooMany() string {
	_, m := l.look()
	limit := deviceLimit(m)
	ids, _ := l.running(nil)
	if limit == 0 || len(ids) <= limit {
		return ""
	}
	return fmt.Sprintf("chill: %d simulators and emulators are on now, and %d is the most for this computer. Turn off the one you turned on as soon as you can do without it.", len(ids), limit)
}

// userName is the chat or the project that used a device last.
func userName(u queue.User) string { return caller(u.Transcript, u.Dir) }

// turnsOn reports a command that turns devices on, also in a way chill can only
// guess at.
func turnsOn(dir, command string) bool {
	return turnOnText.MatchString(command) ||
		slices.ContainsFunc(detect.SwitchesIn(dir, command), func(sw detect.Switch) bool { return sw.On })
}

var turnOnText = regexp.MustCompile(`simctl\s+boot\s|emulator["']?\s+(-avd\s|@\w)`)
