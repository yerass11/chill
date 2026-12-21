package queue

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

const gb = 1 << 30

func labeled(id, pid, owner int, label string) Entry {
	e := waiting(id, pid, owner)
	e.Label = label
	return e
}

func TestABuildWaitsWhenItDoesNotFitInMemory(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	running := detect.Build{PID: 31, Kind: "ios", Label: "xcodebuild -scheme App build", Bytes: 3 * gb}
	s := State{Waiting: []Entry{labeled(1, 11, 10, "gradlew assembleDebug")}}
	cases := []struct {
		name      string
		available uint64
		builds    []detect.Build
		want      bool
	}{
		{"plenty of room", 12 * gb, []detect.Build{running}, true},
		{"it would go to swap", 4 * gb, []detect.Build{running}, false},
		{"alone it always runs", gb / 2, nil, true},
		{"unknown memory doesn't hold it", 0, []detect.Build{running}, true},
	}
	for _, c := range cases {
		v := view(parents, c.builds...)
		v.Available = c.available
		if got := CanStart(&s, 1, 2, v); got != c.want {
			t.Errorf("%s: CanStart = %v", c.name, got)
		}
	}
}

// A build that has just started hasn't taken its memory yet.
func TestRoomKeepsWhatRunningBuildsWillStillTake(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	s := State{Waiting: []Entry{labeled(1, 11, 10, "xcodebuild -scheme App build")}}
	v := view(parents, detect.Build{PID: 31, Label: "gradle assembleDebug", Bytes: gb / 10})
	v.Available = 9 * gb // enough for iOS, but the Gradle build will take most of it
	if CanStart(&s, 1, 2, v) {
		t.Error("should wait: the running Gradle build hasn't grown yet")
	}
	v.Builds[0].Bytes = 7 * gb // now it has, and 9 GB are still available
	if !CanStart(&s, 1, 2, v) {
		t.Error("should start: the Gradle build is at full size and there is room")
	}
}

func TestLearnRemembersTheBiggestSize(t *testing.T) {
	var s State
	b := detect.Build{PID: 1, Label: "xcodebuild -project App.xcodeproj -scheme Big -destination id=A test", Bytes: 9 * gb}
	Learn(&s, []detect.Build{b})
	b.Bytes = 2 * gb
	Learn(&s, []detect.Build{b})
	// Another simulator, the same project and action.
	if got := Need(&s, "xcodebuild -scheme Big -destination id=B test"); got != 9*gb {
		t.Errorf("Need = %.1f GB, want 9", float64(got)/gb)
	}
	if got := Need(&s, "xcodebuild -scheme Small build"); got >= 9*gb || got < gb {
		t.Errorf("an unknown build needs %.1f GB", float64(got)/gb)
	}
	// One early look at a small build must not make it look tiny.
	Learn(&s, []detect.Build{{PID: 2, Label: "gradle assembleDebug", Bytes: gb / 10}})
	if got := Need(&s, "gradlew assembleDebug"); got < 3*gb {
		t.Errorf("Need after one early look = %.1f GB", float64(got)/gb)
	}
}

func TestWaitSaysThatMemoryIsWhatItWaitsFor(t *testing.T) {
	looks := 0
	var reasons []string
	w := Waiter{
		Store: Store{Dir: t.TempDir()},
		Look: func() (View, Machine) {
			looks++
			v := view(map[int]int{10: 1, 11: 10, 30: 1, 31: 30}, detect.Build{PID: 31, Label: "xcodebuild build", Bytes: 4 * gb})
			m := Machine{MemoryBytes: 24 * gb, FreePercent: 50, Available: 2 * gb}
			if looks > 2 {
				m.Available = 14 * gb
			}
			return v, m
		},
		Sleep:  func(time.Duration) {},
		OnWait: func(st Status) { reasons = append(reasons, st.Reason) },
	}
	res, err := w.Wait(context.Background(), Entry{PID: 11, Owner: 10, Label: "gradlew assembleDebug"})
	if err != nil || !res.Granted || looks != 3 {
		t.Fatalf("res=%+v err=%v looks=%d", res, err, looks)
	}
	if len(reasons) != 2 || reasons[0] != MemoryFull {
		t.Errorf("reasons = %q", reasons)
	}
	// CHILL_MAX is the user's own number: memory doesn't change it.
	looks = 0
	w.Store, w.Override = Store{Dir: t.TempDir()}, 2
	if _, err := w.Wait(context.Background(), Entry{PID: 11, Owner: 10, Label: "gradlew assembleDebug"}); err != nil || looks != 1 {
		t.Errorf("with CHILL_MAX=2: looks = %d, err = %v", looks, err)
	}
}

func TestTouchedDevices(t *testing.T) {
	var s State
	Touch(&s, []string{"ios:id=A", "android:*"}, t0)
	for d, want := range map[string]bool{"ios:id=A": true, "ios:id=B": false, "android:emulator-5554": true, "": false} {
		if _, ok := LastTouch(&s, d); ok != want {
			t.Errorf("LastTouch(%q) = %v, want %v", d, ok, want)
		}
	}
	Touch(&s, []string{"ios:*"}, t0.Add(time.Hour))
	if at, _ := LastTouch(&s, "ios:id=A"); !at.Equal(t0.Add(time.Hour)) {
		t.Errorf("the latest use counts, got %v", at)
	}
}

// Agents may run different versions of chill on one computer. Versions before
// 0.5 rewrite state.json without the fields they don't know.
func TestNotesSurviveAnOlderChill(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	if err := st.Update(func(s *State) error {
		Touch(s, []string{"ios:id=A"}, t0)
		Learn(s, []detect.Build{{Label: "gradle test", Bytes: 9 * gb}})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(st.statePath(), []byte(`{"next_id":7,"waiting":null,"granted":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := st.Load()
	if _, ok := LastTouch(&s, "ios:id=A"); err != nil || !ok || Need(&s, "gradle test") != 9*gb || s.NextID != 7 {
		t.Errorf("state = %+v, %v", s, err)
	}
}
