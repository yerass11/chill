package queue

import (
	"slices"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

// Small jobs don't take turns: a unit test that runs for two seconds shouldn't
// wait ten minutes for an app build. chill learns which ones are small from
// how long they took before, and gives each a minute. If one runs longer after
// all, it counts as a build like any other.

const (
	SmallRun  = 20 * time.Second // the longest a small job has taken lately
	SmallFor  = time.Minute      // how long it takes no place
	MaxSmall  = 4                // how many run beside the builds at once
	smallSize = 1 << 30          // the most memory it may take
	lastRuns  = 5                // how many runs chill remembers of each job
)

// mayBeSmall lists the kinds of jobs that can be small. App builds aren't
// among them: Gradle may finish in a second when nothing changed, and take
// minutes the next time.
var mayBeSmall = map[string]bool{
	"go": true, "python": true, "js-test": true, "script": true, "swift": true, "web": true,
}

// Small reports whether a job may run at once, beside the builds.
func Small(s *State, e Entry) bool {
	if !mayBeSmall[e.Kind] || len(s.Passing) >= MaxSmall || s.Sizes[sizeKey(e.Label)] > smallSize {
		return false
	}
	took := s.Took[e.Key]
	if slices.ContainsFunc(took, func(sec int) bool { return sec > int(SmallRun/time.Second) }) {
		return false
	}
	return e.Named || e.Key != "" && len(took) >= 2
}

// Pass lets a small job run beside the builds.
func Pass(s *State, e Entry, now time.Time) {
	e.Since = now
	s.Passing = append(s.Passing, e)
}

// passing reports whether a running build is a small job let past the queue.
func passing(s *State, b detect.Build, v View) bool {
	return slices.ContainsFunc(s.Passing, func(e Entry) bool {
		return mayBeSmall[b.Kind] && v.DescendsFrom(b.PID, e.Owner)
	})
}

// JobKey names a job in the folder it runs in, "" if that isn't known: every
// project has its own "npm test". A command that runs several builds is a job
// of its own.
func JobKey(j detect.Job) string {
	if j.Dir == "" {
		return ""
	}
	var keys []string
	for _, p := range j.Parts {
		if k := sizeKey(p.Label); !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	return j.Dir + " " + strings.Join(keys, " + ")
}

// JobKind is the kind of the job's first build, or of the first that always
// takes turns.
func JobKind(j detect.Job) string {
	for _, p := range j.Parts {
		if !mayBeSmall[p.Kind] {
			return p.Kind
		}
	}
	return j.Kind
}

// Started notes when a job began, to learn how long it takes.
func Started(s *State, e Entry, now time.Time) {
	if e.Key != "" && mayBeSmall[e.Kind] {
		s.Begun = append(s.Begun, Entry{Owner: e.Owner, Label: e.Label, Key: e.Key, Since: now})
	}
}

// Ended notes that a command of this agent has ended. Only one that did its
// work (ok) says how long the job takes: a failed one may have stopped early.
func Ended(s *State, owner int, label string, now time.Time, ok bool) {
	is := func(e Entry) bool { return e.Owner == owner && e.Label == label }
	if i := slices.IndexFunc(s.Passing, is); i >= 0 {
		s.Passing = slices.Delete(s.Passing, i, i+1)
	}
	i := slices.IndexFunc(s.Begun, is)
	if i < 0 {
		return
	}
	e := s.Begun[i]
	s.Begun = slices.Delete(s.Begun, i, i+1)
	if !ok {
		return
	}
	if s.Took == nil || len(s.Took) > 500 {
		s.Took = map[string][]int{}
	}
	took := append(s.Took[e.Key], int(now.Sub(e.Since).Round(time.Second)/time.Second))
	s.Took[e.Key] = took[max(0, len(took)-lastRuns):]
}
