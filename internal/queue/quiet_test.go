package queue

import (
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

// works is build pid after it has used cpu of processor time.
func works(pid int, cpu time.Duration) detect.Build {
	return detect.Build{PID: pid, Kind: "ios", Label: "xcodebuild test", Devices: []string{"ios:id=A"},
		Work: detect.Work{CPU: cpu, Tree: 1, Known: true}}
}

// watchFor looks at a build once a second while it uses rate processors.
func watchFor(s *State, now *time.Time, cpu *time.Duration, d time.Duration, rate float64, parents map[int]int) {
	for end := now.Add(d); now.Before(end); {
		*now = now.Add(time.Second)
		*cpu += time.Duration(rate * float64(time.Second))
		Prune(s, *now, view(parents, works(31, *cpu)))
	}
}

func TestAStuckBuildLosesItsPlace(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 20: 1, 21: 20, 30: 1, 31: 30}
	s := State{Waiting: []Entry{waiting(1, 11, 10), waiting(2, 21, 20, "ios:id=A")}}
	now, cpu := t0, time.Duration(0)
	can := func(id int) bool { return CanStart(&s, id, 1, view(parents, works(31, cpu))) }

	// A test that works: the quietest one measured took 0.58 of a processor.
	watchFor(&s, &now, &cpu, 10*time.Minute, 0.58, parents)
	if can(1) {
		t.Fatal("a working build lost its place")
	}
	// Stuck: only its simulator idles.
	watchFor(&s, &now, &cpu, 2*time.Minute, 0.1, parents)
	if can(1) {
		t.Fatal("two quiet minutes are not enough")
	}
	watchFor(&s, &now, &cpu, 2*time.Minute, 0.1, parents)
	if !can(1) {
		t.Fatal("a build that hasn't worked for 3 minutes still holds the only place")
	}
	s.Waiting = s.Waiting[1:]
	if can(2) {
		t.Error("the stuck build still uses simulator A")
	}
	// It wasn't stuck after all.
	watchFor(&s, &now, &cpu, time.Minute, 2, parents)
	s.Waiting = []Entry{waiting(1, 11, 10)}
	if can(1) {
		t.Error("a build that works again must take a place")
	}
}

func TestOnlyWatchedTimeCountsAsQuiet(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	s := State{Waiting: []Entry{waiting(1, 11, 10)}}
	Prune(&s, t0, view(parents, works(31, 0)))
	// Nobody looked for an hour: the Mac may have slept.
	Prune(&s, t0.Add(time.Hour), view(parents, works(31, time.Second)))
	if CanStart(&s, 1, 1, view(parents, works(31, time.Second))) {
		t.Error("one look after an hour can't tell that a build is stuck")
	}
}

func TestABuildThatStartsProcessesWorks(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	s := State{Waiting: []Entry{waiting(1, 11, 10)}}
	for i := 0; i < 300; i++ {
		b := works(31, 0) // quick compilers end before their time is seen
		b.Work.Tree = uint64(i)
		Prune(&s, t0.Add(time.Duration(i)*time.Second), view(parents, b))
	}
	if CanStart(&s, 1, 1, view(parents, works(31, 0))) {
		t.Error("a build with new processes every second isn't stuck")
	}
}

func TestWorkOutOfSightIsNeverStuck(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	docker := detect.Build{PID: 31, Kind: "docker", Label: "docker build ."}
	s := State{Waiting: []Entry{waiting(1, 11, 10)}}
	for i := 0; i < 600; i++ {
		Prune(&s, t0.Add(time.Duration(i)*time.Second), view(parents, docker))
	}
	if CanStart(&s, 1, 1, view(parents, docker)) {
		t.Error("docker builds in a server: its quiet client says nothing")
	}
}

func TestATurnWithAStuckBuildInsideIsFree(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	s := State{Waiting: []Entry{waiting(1, 11, 10)},
		Granted: []Entry{{ID: 9, Owner: 30, Pinned: true, Script: "verify.sh", Since: t0, Seen: t0}}}
	now, cpu := t0, time.Duration(0)
	watchFor(&s, &now, &cpu, 5*time.Minute, 0, parents)
	if !CanStart(&s, 1, 1, view(parents, works(31, cpu))) {
		t.Error("the script's only build is stuck, its turn should be free")
	}
}

func TestSmallJobsDoNotWait(t *testing.T) {
	test := Entry{Owner: 10, Kind: "go", Label: "go test ./a", Key: "/p go test ./a"}
	var s State
	if Small(&s, test) {
		t.Error("nobody knows yet how long it takes")
	}
	run := func(d time.Duration, ok bool) {
		Started(&s, test, t0)
		Ended(&s, 10, test.Label, t0.Add(d), ok)
	}
	run(4*time.Second, true)
	run(6*time.Second, true)
	if !Small(&s, test) {
		t.Error("two runs took seconds: it's small")
	}
	run(time.Second, false) // failed early: says nothing
	run(3*time.Minute, true)
	if Small(&s, test) {
		t.Error("its last run took 3 minutes")
	}
	for range 5 {
		run(5*time.Second, true)
	}
	if !Small(&s, test) {
		t.Error("the last five runs took seconds")
	}
	s.Sizes = map[string]uint64{"go test ./a": 3 << 30}
	if Small(&s, test) {
		t.Error("it takes 3 GB")
	}

	// An app build may be quick when nothing changed and slow the next time.
	gradle := Entry{Owner: 10, Kind: "android", Label: "gradlew test", Key: "/p gradle test"}
	for range 5 {
		Started(&s, gradle, t0)
		Ended(&s, 10, gradle.Label, t0.Add(time.Second), true)
	}
	if Small(&s, gradle) {
		t.Error("app builds always take turns")
	}
	named := Entry{Owner: 10, Kind: "python", Label: "pytest test_a.py", Key: "/p pytest test_a.py", Named: true}
	if !Small(&s, named) {
		t.Error("a named test file is small from the start")
	}
}

func TestASmallJobTakesNoPlaceForAMinute(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 20: 1, 21: 20, 12: 10}
	s := State{Waiting: []Entry{waiting(1, 21, 20)}}
	Pass(&s, Entry{PID: 11, Owner: 10, Kind: "go", Label: "go test ./a"}, t0)
	v := view(parents, detect.Build{PID: 12, Kind: "go", Label: "go test ./a"})
	Prune(&s, t0.Add(10*time.Second), v)
	if !CanStart(&s, 1, 1, v) {
		t.Error("a small job should leave room for a build")
	}
	Prune(&s, t0.Add(2*time.Minute), v)
	if CanStart(&s, 1, 1, v) {
		t.Error("after a minute it isn't small any more")
	}
	// Only a few at once.
	s = State{}
	e := Entry{PID: 11, Owner: 10, Kind: "python", Label: "pytest a.py", Named: true}
	for range MaxSmall {
		if !Small(&s, e) {
			t.Fatal("there is room for more small jobs")
		}
		Pass(&s, e, t0)
	}
	if Small(&s, e) {
		t.Errorf("more than %d small jobs at once", MaxSmall)
	}
}

func TestReplacingAStuckBuildTakesItsTurnAtOnce(t *testing.T) {
	parents := map[int]int{10: 1, 11: 10, 20: 1, 21: 20, 31: 10}
	s := State{Waiting: []Entry{waiting(1, 21, 20)}, NextID: 1}
	v := view(parents, works(31, 0))
	id := Add(&s, Entry{PID: 11, Owner: 10, Label: "xcodebuild test", Devices: []string{"ios:id=A"}, Kills: []int{31}})
	if !CanStart(&s, id, 1, v) {
		t.Fatal("it waits for the build it is going to stop itself")
	}
	if CanStart(&s, 1, 1, v) {
		t.Fatal("the others still wait")
	}
	Grant(&s, id, t0, v)
	// The stuck build is gone, the new one runs: the other agent still waits.
	v = view(map[int]int{10: 1, 20: 1, 21: 20, 32: 10}, works(32, 0))
	Prune(&s, t0.Add(5*time.Second), v)
	if len(s.Granted) != 0 || CanStart(&s, 1, 1, v) {
		t.Error("the new build should have used up the turn and hold the only place")
	}
}

func TestReplacingABuildThatTookNoPlaceWaits(t *testing.T) {
	// Build 31 is stuck and lost its place; build 41 got it.
	parents := map[int]int{10: 1, 11: 10, 31: 10, 40: 1, 41: 40}
	other := detect.Build{PID: 41, Kind: "android", Label: "gradlew test"}
	v := view(parents, works(31, 0), other)
	s := State{Running: []Run{{PID: 31, Seen: t0, Tree: 1, Quiet: QuietFor}}}
	id := Add(&s, Entry{PID: 11, Owner: 10, Label: "xcodebuild test", Devices: []string{"ios:id=A"}, Kills: []int{31}})
	if CanStart(&s, id, 1, v) {
		t.Error("two builds would run at once")
	}
	if !CanStart(&s, id, 2, v) {
		t.Error("there is a place, and simulator A will be free")
	}
	// A script whose only build it stops gives its turn up too.
	s = State{Granted: []Entry{{ID: 9, Owner: 10, Pinned: true, Script: "verify.sh", Devices: []string{"ios:id=A"}, Since: t0, Seen: t0}}, NextID: 9}
	id = Add(&s, Entry{PID: 11, Owner: 10, Devices: []string{"ios:id=A"}, Kills: []int{31}})
	if !CanStart(&s, id, 1, view(parents, works(31, 0))) {
		t.Error("the script's turn should be free")
	}
}

func TestAnAskedCommandKeepsItsPlaceInLine(t *testing.T) {
	s := State{NextID: 7}
	Ask(&s, Entry{ID: 5, Owner: 10, Label: "gradlew test"}, t0)
	Add(&s, waiting(0, 21, 20))
	if !Asked(&s, 10, "gradlew test") || Asked(&s, 10, "gradlew lint") {
		t.Error("Asked should know the command it was called for")
	}
	e, ok := Claim(&s, 5)
	if !ok || e.Label != "gradlew test" {
		t.Fatalf("ticket 5 = %+v, %v", e, ok)
	}
	Add(&s, e)
	if Position(&s, 5) != 1 {
		t.Errorf("ticket 5 is number %d in line, want 1", Position(&s, 5))
	}
	if _, ok := Claim(&s, 5); ok {
		t.Error("a ticket works once")
	}
	Ask(&s, Entry{ID: 6, Owner: 10, Label: "x"}, t0)
	Prune(&s, t0.Add(time.Hour), view(map[int]int{10: 1}))
	if _, ok := Claim(&s, 6); ok {
		t.Error("an old ticket should be gone")
	}
}

func TestHoldersSayWhoAndHowLong(t *testing.T) {
	parents := map[int]int{10: 1, 30: 10, 31: 30, 40: 1}
	s := State{}
	Grant(&s, Add(&s, Entry{PID: 10, Owner: 10, Label: "gradlew test", From: "Shop app"}), t0, view(map[int]int{10: 1}))
	b := detect.Build{PID: 31, Kind: "android", Label: "gradle test", Age: 90 * time.Second}
	hand := detect.Build{PID: 40, Kind: "ios", Label: "xcodebuild build", Age: 5 * time.Second}
	v := view(parents, b, hand)
	Prune(&s, t0.Add(time.Second), v)
	got := Holders(&s, t0.Add(time.Second), v)
	if len(got) != 2 || got[0].From != "Shop app" || got[0].For != 90*time.Second || got[1].From != "" || got[0].Stuck {
		t.Errorf("holders = %+v", got)
	}
}
