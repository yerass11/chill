package queue

import (
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

var t0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

// view builds a View from a process tree given as child→parent pairs and the
// builds running in it.
func view(parents map[int]int, builds ...detect.Build) View {
	return View{
		Builds: builds,
		Alive: func(pid int) bool {
			_, ok := parents[pid]
			return ok
		},
		DescendsFrom: func(pid, root int) bool {
			for p := parents[pid]; p > 1; p = parents[p] {
				if p == root {
					return true
				}
			}
			return false
		},
	}
}

func waiting(id, pid, owner int, devices ...string) Entry {
	return Entry{ID: id, PID: pid, Owner: owner, Devices: devices, Since: t0}
}

func TestFirstWaiterStartsWhenThereIsRoom(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10), waiting(2, 21, 20)}}
	v := view(map[int]int{10: 1, 11: 10, 20: 1, 21: 20})
	if !CanStart(&s, 1, 1, v) {
		t.Error("#1 should start: nothing runs and the limit is 1")
	}
	if CanStart(&s, 2, 1, v) {
		t.Error("#2 should wait behind #1")
	}
	if !CanStart(&s, 2, 2, v) {
		t.Error("#2 should start when the limit is 2")
	}
}

func TestRunningBuildsTakeRoom(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10)}}
	v := view(map[int]int{10: 1, 11: 10, 30: 1, 31: 30}, detect.Build{PID: 31, Kind: "ios"})
	if CanStart(&s, 1, 1, v) {
		t.Error("#1 should wait: a build outside chill already runs")
	}
}

func TestBusyDeviceMakesOnlyItsUsersWait(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10, "ios:id=A"), waiting(2, 21, 20)}}
	v := view(map[int]int{10: 1, 11: 10, 20: 1, 21: 20, 30: 1, 31: 30},
		detect.Build{PID: 31, Kind: "ios", Devices: []string{"ios:id=A"}})
	if CanStart(&s, 1, 3, v) {
		t.Error("#1 should wait for simulator A")
	}
	if !CanStart(&s, 2, 3, v) {
		t.Error("#2 needs no device and should go ahead of #1")
	}
}

func TestAnyAndroidDeviceConflictsWithAll(t *testing.T) {
	if !conflicts([]string{"android:*"}, map[string]bool{"android:emulator-5554": true}) {
		t.Error("android:* should conflict with a busy emulator")
	}
	if !conflicts([]string{"android:emulator-5554"}, map[string]bool{"android:*": true}) {
		t.Error("a single emulator should conflict with android:*")
	}
	if conflicts([]string{"android:emulator-5556"}, map[string]bool{"android:emulator-5554": true}) {
		t.Error("two different emulators don't conflict")
	}
}

func TestGrantCountsUntilItsBuildShowsUp(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10), waiting(2, 21, 20)}}
	parents := map[int]int{10: 1, 11: 10, 20: 1, 21: 20}
	Grant(&s, 1, t0, view(parents))
	if CanStart(&s, 2, 1, view(parents)) {
		t.Error("#2 should wait: #1 has the turn")
	}
	// #1's build starts under its agent: the grant is used up, the build counts.
	parents[12] = 10
	v := view(parents, detect.Build{PID: 12, Kind: "android"})
	Prune(&s, t0.Add(5*time.Second), v)
	if len(s.Granted) != 0 {
		t.Errorf("grant should be used up, got %+v", s.Granted)
	}
	if CanStart(&s, 2, 1, v) {
		t.Error("#2 should still wait: #1's build runs")
	}
	// The build ends.
	delete(parents, 12)
	if !CanStart(&s, 2, 1, view(parents)) {
		t.Error("#2 should start once #1's build is done")
	}
}

// One agent can run two commands at once (parallel tool calls), so two grants
// can share an owner. Each build that shows up uses up one grant, the oldest.
func TestEachBuildUsesUpOneGrantOfItsAgent(t *testing.T) {
	// Agent 10 waits twice (hooks 11 and 13); agent 20 waits once.
	s := State{Waiting: []Entry{waiting(1, 11, 10), waiting(2, 13, 10), waiting(3, 21, 20)}}
	parents := map[int]int{10: 1, 11: 10, 13: 10, 20: 1, 21: 20}
	Grant(&s, 1, t0, view(parents))
	Grant(&s, 2, t0, view(parents))
	// The first build starts under agent 10.
	parents[12] = 10
	v := view(parents, detect.Build{PID: 12, Kind: "ios"})
	for i := 0; i < 2; i++ { // Prune runs again and again; the answer must not change.
		Prune(&s, t0.Add(time.Duration(i+1)*time.Second), v)
		if len(s.Granted) != 1 || s.Granted[0].ID != 2 {
			t.Fatalf("pass %d: one build should use up only the oldest grant, got %+v", i+1, s.Granted)
		}
	}
	if CanStart(&s, 3, 2, v) {
		t.Error("#3 should wait: one build runs and #2 still holds the other place")
	}
	// The second build starts too: now #2 is used up.
	parents[14] = 10
	v = view(parents, detect.Build{PID: 12, Kind: "ios"}, detect.Build{PID: 14, Kind: "android"})
	Prune(&s, t0.Add(3*time.Second), v)
	if len(s.Granted) != 0 {
		t.Errorf("both grants should be used up, got %+v", s.Granted)
	}
}

func TestUnusedGrantExpires(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10)}}
	parents := map[int]int{10: 1, 11: 10}
	Grant(&s, 1, t0, view(parents))
	Prune(&s, t0.Add(GrantTTL+time.Second), view(parents))
	if len(s.Granted) != 0 {
		t.Error("a grant whose build never started should expire")
	}
}

func TestFinishedCommandGivesItsTurnBack(t *testing.T) {
	// Agent 10 got two turns: a quick swift build that ends before anyone
	// sees its process, and a gradle build that hasn't started yet.
	a, b := waiting(1, 11, 10), waiting(2, 13, 10)
	a.Label, b.Label = "swift build", "./gradlew assembleDebug"
	pinned := Entry{ID: 3, PID: 50, Owner: 50, Pinned: true, Label: "swift build"}
	s := State{Waiting: []Entry{a, b, pinned}}
	parents := map[int]int{10: 1, 11: 10, 13: 10, 50: 1}
	for id := 1; id <= 3; id++ {
		Grant(&s, id, t0, view(parents))
	}
	Done(&s, 10, "swift build")
	if len(s.Granted) != 2 || s.Granted[0].ID != 2 || s.Granted[1].ID != 3 {
		t.Fatalf("the finished command's turn should be freed, and only it: got %+v", s.Granted)
	}
	// Another agent's command, or a chill run, never frees a turn it doesn't own.
	Done(&s, 20, "./gradlew assembleDebug")
	Done(&s, 50, "swift build")
	if len(s.Granted) != 2 {
		t.Errorf("turns of others must stay, got %+v", s.Granted)
	}
}

func TestPinnedGrantLastsWhileItsOwnerLives(t *testing.T) {
	s := State{Waiting: []Entry{{ID: 1, PID: 50, Owner: 50, Pinned: true, Since: t0}}}
	parents := map[int]int{50: 1, 51: 50}
	Grant(&s, 1, t0, view(parents))
	// A build under chill run does not count twice.
	v := view(parents, detect.Build{PID: 51, Kind: "ios"})
	Prune(&s, t0.Add(time.Hour), v)
	if len(s.Granted) != 1 {
		t.Fatal("pinned grant should stay while its owner lives")
	}
	if got := Active(&s, v); got != 1 {
		t.Errorf("Active = %d, want 1", got)
	}
	delete(parents, 50)
	delete(parents, 51)
	Prune(&s, t0.Add(time.Hour), view(parents))
	if len(s.Granted) != 0 {
		t.Error("pinned grant should end with its owner")
	}
}

func TestDeadWaitersLeaveTheQueue(t *testing.T) {
	s := State{Waiting: []Entry{waiting(1, 11, 10), waiting(2, 21, 20)}}
	Prune(&s, t0, view(map[int]int{20: 1, 21: 20}))
	if len(s.Waiting) != 1 || s.Waiting[0].ID != 2 {
		t.Errorf("waiting = %+v", s.Waiting)
	}
}

func TestLimit(t *testing.T) {
	const gb = 1 << 30
	cases := []struct {
		m        Machine
		override int
		want     int
	}{
		{Machine{MemoryBytes: 24 * gb, FreePercent: 50, Heat: 0}, 0, 2},
		{Machine{MemoryBytes: 16 * gb, FreePercent: 50, Heat: 0}, 0, 1},
		{Machine{MemoryBytes: 64 * gb, FreePercent: 50, Heat: 0}, 0, 4},
		{Machine{MemoryBytes: 128 * gb, FreePercent: 50, Heat: 0}, 0, 4},
		{Machine{MemoryBytes: 48 * gb, FreePercent: 50, Heat: 1}, 0, 3},
		{Machine{MemoryBytes: 48 * gb, FreePercent: 50, Heat: 2}, 0, 1},
		{Machine{MemoryBytes: 48 * gb, FreePercent: 10, Heat: 0}, 0, 1},
		{Machine{MemoryBytes: 0, FreePercent: -1, Heat: -1}, 0, 2},
		{Machine{MemoryBytes: 16 * gb, FreePercent: 50, Heat: 2}, 3, 3},
	}
	for _, c := range cases {
		if got, _ := Limit(c.m, c.override); got != c.want {
			t.Errorf("Limit(%+v, %d) = %d, want %d", c.m, c.override, got, c.want)
		}
	}
}

// scriptView adds the scripts that run: by the agent they run under.
func scriptView(v View, scripts map[int][]int) View {
	v.Scripts = func(name string, owner int) []int { return scripts[owner] }
	return v
}

// A script may work for minutes before its build, and start several builds. Its
// turn lasts as long as the script does.
func TestAScriptKeepsItsTurnBetweenBuilds(t *testing.T) {
	e := waiting(1, 11, 10)
	e.Script = "verify.sh"
	s := State{Waiting: []Entry{e, waiting(2, 21, 20)}}
	parents := map[int]int{10: 1, 11: 10, 20: 1, 21: 20}
	Grant(&s, 1, t0, view(parents))
	parents[12] = 10 // the script
	runs := map[int][]int{10: {12}}
	at := func(d time.Duration, builds ...detect.Build) {
		t.Helper()
		v := scriptView(view(parents, builds...), runs)
		Prune(&s, t0.Add(d), v)
		if CanStart(&s, 2, 1, v) {
			t.Errorf("after %v: #2 should wait for the script", d)
		}
		if got := Active(&s, v); got != 1 {
			t.Errorf("after %v: Active = %d, want 1: the script and its build are one", d, got)
		}
	}
	at(time.Second)
	at(7 * time.Minute) // still no build
	parents[13] = 12
	at(8*time.Minute, detect.Build{PID: 13, Kind: "ios"})
	delete(parents, 13)
	at(16 * time.Minute) // between two builds

	delete(parents, 12) // the script ends
	v := scriptView(view(parents), nil)
	Prune(&s, t0.Add(17*time.Minute), v)
	if !CanStart(&s, 2, 1, v) {
		t.Errorf("#2 should start once the script is done: %+v", s.Granted)
	}
}

// A script may also build once and then show logs for hours.
func TestAScriptWithoutBuildsGivesItsTurnBack(t *testing.T) {
	e := waiting(1, 11, 10)
	e.Script = "run.sh"
	s := State{Waiting: []Entry{e}}
	parents := map[int]int{10: 1, 11: 10}
	Grant(&s, 1, t0, view(parents))
	parents[12], parents[13] = 10, 12
	runs := map[int][]int{10: {12}}
	Prune(&s, t0.Add(5*time.Minute), scriptView(view(parents, detect.Build{PID: 13}), runs))
	delete(parents, 13)
	Prune(&s, t0.Add(5*time.Minute+ScriptIdle-time.Second), scriptView(view(parents), runs))
	if len(s.Granted) != 1 {
		t.Fatal("the turn should stay a while after the build")
	}
	Prune(&s, t0.Add(5*time.Minute+ScriptIdle+time.Second), scriptView(view(parents), runs))
	if len(s.Granted) != 0 {
		t.Errorf("the turn should be given back: %+v", s.Granted)
	}
}

// The same agent can run a script and a build side by side: each has its turn.
func TestAScriptsBuildLeavesOtherTurnsAlone(t *testing.T) {
	old := waiting(1, 11, 10)
	old.Script = "verify.sh"
	s := State{Waiting: []Entry{old, waiting(2, 13, 10)}}
	parents := map[int]int{10: 1, 11: 10, 13: 10, 9: 10}
	before := scriptView(view(parents), map[int][]int{10: {9}}) // the same script, started earlier
	Grant(&s, 1, t0, before)
	Grant(&s, 2, t0, before)
	Prune(&s, t0.Add(time.Second), before)
	if s.Granted[0].Pinned {
		t.Error("a script that ran before the turn isn't the one that got it")
	}
	parents[12], parents[14] = 10, 12
	v := scriptView(view(parents, detect.Build{PID: 14}), map[int][]int{10: {9, 12}})
	Prune(&s, t0.Add(2*time.Second), v)
	if len(s.Granted) != 2 || s.Granted[0].Owner != 12 || s.Granted[1].ID != 2 {
		t.Errorf("#1 should follow its script and #2 still wait for its build: %+v", s.Granted)
	}
}
