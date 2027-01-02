package queue

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Store keeps the State in a file that every chill process on the machine
// shares, guarded by a file lock.
type Store struct {
	Dir string
}

func (st Store) statePath() string { return filepath.Join(st.Dir, "state.json") }
func (st Store) notesPath() string { return filepath.Join(st.Dir, "notes.json") }

// Load reads the state without locking. A missing or unreadable file is an
// empty queue: the state only describes the next few minutes.
func (st Store) Load() (State, error) {
	var s State
	if b, err := os.ReadFile(st.notesPath()); err == nil && json.Unmarshal(b, &s.Notes) != nil {
		s.Notes = Notes{}
	}
	b, err := os.ReadFile(st.statePath())
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(b, &s) != nil {
		return State{NextID: s.NextID, Notes: s.Notes}, nil
	}
	return s, nil
}

// Locked runs fn while no other chill process holds the lock.
func (st Store) Locked(fn func() error) error {
	if err := os.MkdirAll(st.Dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(st.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return fn()
}

// Update locks the state, lets fn change it and writes it back.
func (st Store) Update(fn func(*State) error) error {
	return st.Locked(func() error { return st.update(fn) })
}

func (st Store) update(fn func(*State) error) error {
	s, err := st.Load()
	if err != nil {
		return err
	}
	before, _ := json.Marshal(s.Notes)
	if err := fn(&s); err != nil {
		return err
	}
	if after, _ := json.Marshal(s.Notes); string(after) != string(before) {
		if err := st.write(st.notesPath(), s.Notes); err != nil {
			return err
		}
	}
	return st.write(st.statePath(), s)
}

// write replaces a file in one step, so that readers never see half of it.
func (st Store) write(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(st.Dir, "state-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Status is what a waiter knows about its wait.
type Status struct {
	ID       int
	Position int // place in the queue, from 1
	Active   int // builds running or about to start
	Limit    int
	Reason   string   // why the limit is what it is
	Holders  []Holder // what runs now
	Waited   time.Duration
}

// Result is how a wait ended.
type Result struct {
	ID      int
	Granted bool // false when the wait was cancelled: the command then runs anyway
	Waited  time.Duration
	Holders []Holder // what it waited for, at the last look
}

// Waiter waits for a turn.
type Waiter struct {
	Store    Store
	Look     func() (View, Machine) // what runs now, and the machine
	Override int                    // CHILL_MAX, 0 for automatic
	Now      func() time.Time
	Sleep    func(time.Duration)
	OnWait   func(Status) // called after each look that didn't give the turn
}

// Interval is how often a waiter looks again.
const Interval = time.Second

// Wait puts e in the queue and returns once it may start or ctx ends.
func (w Waiter) Wait(ctx context.Context, e Entry) (Result, error) {
	now := w.Now
	if now == nil {
		now = time.Now
	}
	sleep := w.Sleep
	if sleep == nil {
		sleep = func(d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	start := now()
	e.Since = start
	var res Result
	if err := w.Store.Update(func(s *State) error {
		res.ID = Add(s, e)
		return nil
	}); err != nil {
		return res, err
	}
	defer func() {
		if !res.Granted {
			_ = w.Store.Update(func(s *State) error {
				Remove(s, res.ID)
				return nil
			})
		}
	}()

	for {
		if ctx.Err() != nil {
			res.Waited = now().Sub(start)
			return res, nil
		}
		v, m := w.Look()
		limit, reason := Limit(m, w.Override)
		if w.Override == 0 {
			v.Available = m.Available
		}
		st := Status{ID: res.ID, Limit: limit, Reason: reason}
		err := w.Store.Update(func(s *State) error {
			Prune(s, now(), v)
			Learn(s, v.Builds)
			if Position(s, res.ID) == 0 {
				// Pruned by mistake (say, the PID looked dead): wait again.
				e.ID = res.ID
				Add(s, e)
			}
			if CanStart(s, res.ID, limit, v) {
				Grant(s, res.ID, now(), v)
				Touch(s, e.Devices, now())
				Started(s, e, now())
				res.Granted = true
				return nil
			}
			st.Position = Position(s, res.ID)
			st.Active = Active(s, v)
			st.Holders = Holders(s, now(), v)
			if st.Active < limit && !conflicts(e.Devices, busyDevices(s, v)) {
				st.Reason = MemoryFull
			}
			return nil
		})
		if err != nil {
			return res, err
		}
		res.Waited = now().Sub(start)
		if res.Granted {
			return res, nil
		}
		st.Waited, res.Holders = res.Waited, st.Holders
		if w.OnWait != nil {
			w.OnWait(st)
		}
		sleep(Interval)
	}
}
