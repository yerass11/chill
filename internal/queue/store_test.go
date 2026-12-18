package queue

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

func TestStoreUpdatesDontLoseWrites(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := st.Update(func(s *State) error {
				Add(s, Entry{PID: 1})
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	s, err := st.Load()
	if err != nil {
		t.Fatal(err)
	}
	if s.NextID != 20 || len(s.Waiting) != 20 {
		t.Errorf("NextID=%d waiting=%d, want 20 and 20", s.NextID, len(s.Waiting))
	}
}

func TestLoadOfMissingStateIsEmpty(t *testing.T) {
	s, err := Store{Dir: t.TempDir()}.Load()
	if err != nil || s.NextID != 0 || len(s.Waiting) != 0 {
		t.Errorf("s=%+v err=%v", s, err)
	}
}

// fakeMachine reports one running build for the first `busy` looks, then none.
type fakeMachine struct {
	busy  int
	looks int
}

func (f *fakeMachine) look() (View, Machine) {
	f.looks++
	parents := map[int]int{10: 1, 11: 10, 30: 1, 31: 30}
	var builds []detect.Build
	if f.looks <= f.busy {
		builds = []detect.Build{{PID: 31, Kind: "ios"}}
	}
	return view(parents, builds...), Machine{MemoryBytes: 12 << 30, FreePercent: 50}
}

func TestWaitGetsTurnWhenTheRunningBuildEnds(t *testing.T) {
	f := &fakeMachine{busy: 3}
	var positions []int
	w := Waiter{
		Store:  Store{Dir: t.TempDir()},
		Look:   f.look,
		Sleep:  func(time.Duration) {},
		OnWait: func(st Status) { positions = append(positions, st.Position) },
	}
	got, err := w.Wait(context.Background(), Entry{PID: 11, Owner: 10, Label: "xcodebuild"})
	if err != nil || !got.Granted {
		t.Fatalf("Wait = %+v, %v", got, err)
	}
	if f.looks != 4 {
		t.Errorf("looked %d times, want 4", f.looks)
	}
	if len(positions) == 0 || positions[0] != 1 {
		t.Errorf("positions = %v", positions)
	}
	s, _ := w.Store.Load()
	if len(s.Waiting) != 0 || len(s.Granted) != 1 {
		t.Errorf("state = %+v", s)
	}
}

func TestWaitGivesUpWhenCancelledAndLeavesTheQueue(t *testing.T) {
	f := &fakeMachine{busy: 1 << 30}
	ctx, cancel := context.WithCancel(context.Background())
	w := Waiter{
		Store: Store{Dir: t.TempDir()},
		Look:  f.look,
		Sleep: func(time.Duration) {
			if f.looks > 2 {
				cancel()
			}
		},
	}
	got, err := w.Wait(ctx, Entry{PID: 11, Owner: 10})
	if err != nil || got.Granted {
		t.Fatalf("Wait = %+v, %v; want not granted", got, err)
	}
	s, _ := w.Store.Load()
	if len(s.Waiting) != 0 || len(s.Granted) != 0 {
		t.Errorf("state should be empty, got %+v", s)
	}
}
