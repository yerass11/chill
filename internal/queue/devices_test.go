package queue

import (
	"slices"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

func TestTurnOn(t *testing.T) {
	now := time.Now()
	on := func(d string) detect.Switch { return detect.Switch{Device: d, On: true} }
	off := func(d string) detect.Switch { return detect.Switch{Device: d} }
	guess := detect.Switch{Device: "ios:?$U", On: true, Guess: true}
	sw := func(s ...detect.Switch) []detect.Switch { return s }
	cases := []struct {
		name     string
		on       []string
		switches []detect.Switch
		want     bool
	}{
		{"the second", []string{"ios:id=A"}, sw(on("ios:id=B")), true},
		{"the third", []string{"ios:id=A", "ios:id=B"}, sw(on("ios:id=C")), false},
		{"an emulator counts too", []string{"ios:id=A", "ios:id=B"}, sw(on("android:avd=p")), false},
		{"beside an emulator", []string{"ios:id=A", "android:avd=p"}, sw(on("ios:id=C")), false},
		{"on already", []string{"ios:id=A", "ios:id=B"}, sw(on("ios:id=B"), on("ios:id=B")), true},
		{"on already, with too many on", []string{"ios:id=A", "ios:id=B", "ios:id=C"}, sw(on("ios:id=B")), true},
		{"three at once", nil, sw(on("ios:?a"), on("ios:?b"), on("ios:?c")), false},
		{"two at once", nil, sw(on("ios:?a"), on("ios:?b")), true},
		{"an unknown one", []string{"ios:id=A", "ios:id=B"}, sw(on("ios:?$U")), false},
		{"a script may mean one that is on", []string{"ios:id=A", "ios:id=B"}, sw(guess), true},
		{"in place of another", []string{"ios:id=A", "ios:id=B"}, sw(off("ios:id=A"), on("ios:id=C")), true},
		{"in place of an unknown one", []string{"ios:id=A", "ios:id=B"}, sw(off("ios:?$U"), on("ios:?$U")), true},
		{"off too late", []string{"ios:id=A", "ios:id=B"}, sw(on("ios:id=C"), off("ios:id=A")), false},
		{"all off first", []string{"ios:id=A", "ios:id=B"}, sw(off("ios:*"), on("ios:id=C"), on("ios:id=D")), true},
		{"all simulators off, the emulators stay", []string{"android:avd=p", "android:avd=q"}, sw(off("ios:*"), on("ios:id=C")), false},
		{"any simulator, one is on", []string{"ios:id=A", "ios:id=B"}, sw(on("ios:*")), true},
		{"any simulator, none is on", []string{"android:avd=p", "android:avd=q"}, sw(on("ios:*")), false},
		{"nothing to do with devices", []string{"ios:id=A", "ios:id=B", "ios:id=C"}, nil, true},
	}
	for _, c := range cases {
		var s State
		if got := TurnOn(&s, 7, c.on, c.switches, 2, now); got != c.want {
			t.Errorf("%s: TurnOn = %v", c.name, got)
		}
		if !c.want && len(s.Starting) > 0 {
			t.Errorf("%s: refused, but counted: %v", c.name, s.Starting)
		}
		if !TurnOn(&State{}, 7, c.on, c.switches, 0, now) {
			t.Errorf("%s: refused without a limit", c.name)
		}
	}
}

// A simulator takes a few seconds to show up in the process list. Two agents
// that turn one on in the same moment must not both get the last place.
func TestTurnOnCountsThoseStarting(t *testing.T) {
	now := time.Now()
	on := func(d string) []detect.Switch { return []detect.Switch{{Device: d, On: true}} }
	var s State
	if !TurnOn(&s, 7, []string{"ios:id=A"}, on("ios:id=B"), 2, now) {
		t.Fatal("the second was refused")
	}
	if TurnOn(&s, 8, []string{"ios:id=A"}, on("ios:id=C"), 2, now) {
		t.Error("a third one started while the second was starting")
	}
	if !TurnOn(&s, 8, []string{"ios:id=A"}, on("ios:id=B"), 2, now) {
		t.Error("the one that is starting isn't another one")
	}
	if !TurnOn(&s, 8, []string{"ios:id=B"}, on("ios:id=C"), 2, now) {
		t.Error("B was counted twice once it was on")
	}

	// A name only the shell knows: it is the next one that shows up.
	s = State{}
	TurnOn(&s, 7, []string{"ios:id=A"}, on("ios:?$U"), 2, now)
	if TurnOn(&s, 8, []string{"ios:id=A"}, on("ios:id=C"), 2, now) {
		t.Error("an unknown one that is starting wasn't counted")
	}
	if got := On(&s, []string{"ios:id=A", "ios:id=X"}, now); !slices.Equal(got, []string{"ios:id=A", "ios:id=X"}) {
		t.Errorf("the unknown one showed up, but On = %v", got)
	}

	// Its command ended, or it never came.
	s = State{}
	TurnOn(&s, 7, nil, on("ios:id=B"), 2, now)
	Settled(&s, 7, now)
	if got := On(&s, nil, now.Add(settleFor+time.Second)); len(got) != 0 {
		t.Errorf("On after the command ended = %v", got)
	}
	TurnOn(&s, 7, nil, on("ios:id=B"), 2, now)
	if got := On(&s, nil, now.Add(StartingFor+time.Second)); len(got) != 0 {
		t.Errorf("On after %v = %v", StartingFor, got)
	}
}

func TestDeviceLimit(t *testing.T) {
	for gb, want := range map[uint64]int{0: 2, 8: 2, 16: 2, 24: 2, 36: 3, 48: 4, 64: 5, 128: 10} {
		if got := DeviceLimit(Machine{MemoryBytes: gb << 30}, ""); got != want {
			t.Errorf("%d GB: %d, want %d", gb, got, want)
		}
	}
	for set, want := range map[string]int{"1": 1, "5": 5, "0": 0, "two": 2, "-1": 2} {
		if got := DeviceLimit(Machine{MemoryBytes: 24 << 30}, set); got != want {
			t.Errorf("CHILL_MAX_DEVICES=%s: %d, want %d", set, got, want)
		}
	}
}

func TestUseKeepsWho(t *testing.T) {
	now := time.Now()
	var s State
	Use(&s, []string{"ios:id=A"}, User{Session: "one"}, now.Add(-time.Hour))
	Use(&s, []string{"ios:id=A"}, User{Session: "two", Transcript: "/t"}, now)
	if u := s.Users["ios:id=A"]; u.Session != "two" || u.Transcript != "/t" {
		t.Errorf("user = %+v", u)
	}
	if at, ok := LastTouch(&s, "ios:id=A"); !ok || !at.Equal(now) {
		t.Errorf("last touch = %v, %v", at, ok)
	}
	Use(&s, []string{"ios:id=B"}, User{Session: "two"}, now.Add(72*time.Hour))
	if len(s.Users) != 1 {
		t.Errorf("users of devices long forgotten stay: %v", s.Users)
	}
}
