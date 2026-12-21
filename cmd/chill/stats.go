package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// totals is what chill has done on this computer, in ~/.chill/stats.json.
type totals struct {
	Since         time.Time `json:"since"`
	Builds        int       `json:"builds"`         // builds agents and chill run started through chill
	Waited        int       `json:"waited"`         // those that waited for their turn
	WaitedSeconds int       `json:"waited_s"`       // all waits together
	LongestWait   int       `json:"longest_wait_s"` //
	Cleanups      int       `json:"cleanups"`       // times something was shut down
	FreedBytes    uint64    `json:"freed_bytes"`    // memory those held
}

func statsPath() string { return filepath.Join(home(), "stats.json") }

// loadStats reads the totals. The first time, it starts from the waits in the
// history that versions before 0.5 kept.
func loadStats() totals {
	var t totals
	if b, err := os.ReadFile(statsPath()); err == nil && json.Unmarshal(b, &t) == nil && !t.Since.IsZero() {
		return t
	}
	t = totals{Since: time.Now()}
	for i, h := range readHistory(1000) {
		if i == 0 {
			t.Since = h.At
		}
		t.wait(time.Duration(h.WaitedSeconds) * time.Second)
	}
	return t
}

func (t *totals) wait(d time.Duration) {
	t.Builds++
	s := int(d.Seconds())
	if s < 1 {
		return
	}
	t.Waited++
	t.WaitedSeconds += s
	if s > t.LongestWait {
		t.LongestWait = s
	}
}

func addStats(fn func(*totals)) {
	_ = store().Locked(func() error {
		t := loadStats()
		fn(&t)
		b, err := json.Marshal(t)
		if err != nil {
			return err
		}
		tmp := statsPath() + ".tmp"
		if err := os.WriteFile(tmp, b, 0o600); err != nil {
			return err
		}
		return os.Rename(tmp, statsPath())
	})
}

func cmdStats(args []string) int {
	t := loadStats()
	if len(args) > 0 && args[0] == "--json" {
		b, _ := json.MarshalIndent(t, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("chill on this computer since %s\n\n", t.Since.Local().Format("Jan 2, 2006"))
	row := func(name, value, note string) {
		fmt.Println(strings.TrimRight(fmt.Sprintf("  %-22s%-10s%s", name, value, note), " "))
	}
	note := ""
	if t.Cleanups > 0 {
		note = fmt.Sprintf("in %d %s", t.Cleanups, plural(t.Cleanups, "cleanup", "cleanups"))
	}
	row("Memory given back", size(t.FreedBytes), note)
	row("Builds seen", fmt.Sprint(t.Builds), "")
	note = ""
	if t.Waited > 0 {
		avg := time.Duration(t.WaitedSeconds/t.Waited) * time.Second
		note = fmt.Sprintf("%s on average, %s at most", avg, time.Duration(t.LongestWait)*time.Second)
	}
	row("Took turns", fmt.Sprint(t.Waited), note)
	return 0
}
