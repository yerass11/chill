package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/queue"
)

type statusJSON struct {
	Version  string     `json:"version"`
	Limit    int        `json:"limit"`
	Reason   string     `json:"reason"`
	Running  []itemJSON `json:"running"`
	Starting []itemJSON `json:"starting"`
	Waiting  []itemJSON `json:"waiting"`

	Devices     int `json:"devices"`      // simulators and emulators that are on
	DeviceLimit int `json:"device_limit"` // 0: none
}

type itemJSON struct {
	ID      int      `json:"id,omitempty"`
	PID     int      `json:"pid"`
	Label   string   `json:"label"`
	Devices []string `json:"devices,omitempty"`
	From    string   `json:"from,omitempty"` // the chat or project it runs for
	Seconds int      `json:"seconds,omitempty"`
	Stuck   bool     `json:"stuck,omitempty"` // it does nothing and takes no place
	Small   bool     `json:"small,omitempty"` // it runs beside the builds
}

func cmdStatus(args []string) int {
	asJSON := len(args) > 0 && args[0] == "--json"
	l := &looker{}
	v, m := l.look()
	limit, reason := queue.Limit(m, maxOverride())
	s, err := store().Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "chill status:", err)
		return 1
	}
	queue.Prune(&s, time.Now(), v)

	on, _ := l.running(nil)
	out := statusJSON{Version: version, Limit: limit, Reason: reason, Devices: len(on), DeviceLimit: deviceLimit(m)}
	for _, h := range queue.Holders(&s, time.Now(), v) {
		it := itemJSON{PID: h.PID, Label: h.Label, Devices: h.Devices, From: h.From, Seconds: int(h.For.Seconds()), Stuck: h.Stuck, Small: h.Small}
		if h.Starts {
			// An agent got its turn; its build hasn't shown up yet.
			out.Starting = append(out.Starting, it)
		} else {
			out.Running = append(out.Running, it)
		}
	}
	for _, w := range s.Waiting {
		out.Waiting = append(out.Waiting, itemJSON{ID: w.ID, PID: w.PID, Label: w.Label, Devices: w.Devices, From: w.From, Seconds: int(time.Since(w.Since).Seconds())})
	}
	if asJSON {
		b, _ := json.MarshalIndent(out, "", "  ")
		fmt.Println(string(b))
		return 0
	}

	fmt.Printf("chill %s · up to %d %s at a time (%s)\n", version, limit, plural(limit, "build", "builds"), reason)
	if out.Devices > 0 {
		most := ""
		if out.DeviceLimit > 0 {
			most = fmt.Sprintf(", %d at most", out.DeviceLimit)
		}
		fmt.Printf("%d %s on%s\n", out.Devices, plural(out.Devices, "simulator or emulator is", "simulators and emulators are"), most)
	}
	section := func(title string, items []itemJSON, numbered bool) {
		if len(items) == 0 {
			return
		}
		fmt.Printf("\n%s (%d):\n", title, len(items))
		for i, it := range items {
			prefix := "  "
			if numbered {
				prefix = fmt.Sprintf("  %d. ", i+1)
			}
			line := prefix + it.Label
			if len(it.Devices) > 0 {
				var names []string
				for _, d := range it.Devices {
					names = append(names, l.nameOf(d))
				}
				line += "  [" + strings.Join(names, ", ") + "]"
			}
			if it.Seconds > 0 {
				line += "  " + (time.Duration(it.Seconds) * time.Second).String()
			}
			if it.From != "" {
				line += "  for " + it.From
			}
			switch {
			case it.Stuck:
				line += "  (stuck: no work for minutes, takes no place)"
			case it.Small:
				line += "  (small: takes no place)"
			}
			fmt.Println(line)
		}
	}
	section("Running", out.Running, false)
	section("Starting", out.Starting, false)
	section("Waiting", out.Waiting, true)
	if len(s.Waiting) > 0 && maxOverride() == 0 && m.Available > 0 && queue.Active(&s, v) > 0 && queue.Active(&s, v) < limit {
		fmt.Printf("\nThe next one needs about %s, and %s of memory is free. See: chill\n", size(queue.Need(&s, s.Waiting[0].Label)), size(m.Available))
	}
	if len(out.Running)+len(out.Starting)+len(out.Waiting) == 0 {
		fmt.Println("\nNo builds running or waiting.")
	}
	if h := readHistory(5); len(h) > 0 {
		fmt.Println("\nRecent waits:")
		for _, e := range h {
			fmt.Printf("  %s  waited %-7s %s\n", e.At.Local().Format("Jan 2 15:04"), (time.Duration(e.WaitedSeconds) * time.Second).String(), e.Label)
			if e.Behind != "" {
				fmt.Printf("  %22s %s\n", "behind", e.Behind)
			}
		}
	}
	return 0
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
