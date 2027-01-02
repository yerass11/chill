package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/yerass11/chill/internal/queue"
)

// patience is how long a command in the background may hold its agent before
// chill asks the agent to let it wait by itself.
var patience = duration("CHILL_TEST_PATIENCE", 15*time.Second)

// maxWait is how long a build waits for its turn. After that it runs anyway.
func maxWait() time.Duration { return duration("CHILL_MAX_WAIT", 30*time.Minute) }

func duration(name string, usual time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(name)); err == nil && d > 0 {
		return d
	}
	return usual
}

// cmdWait runs in front of a command in the background: "chill wait 17; make".
// It returns when it's the command's turn. The turn then lasts as long as the
// shell that runs them both.
func cmdWait(args []string) int {
	if disabled() || len(args) == 0 {
		return 0
	}
	id, _ := strconv.Atoi(args[0])
	var e queue.Entry
	found := false
	err := store().Update(func(s *queue.State) error {
		e, found = queue.Claim(s, id)
		return nil
	})
	if err != nil || !found {
		return 0
	}
	e.PID, e.Owner, e.Pinned = os.Getpid(), os.Getppid(), true
	if e.Script == "" {
		e.Script = "chill wait" // like a script, it gives its turn back when it runs no build for long
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	ctx, cancel := context.WithTimeout(context.Background(), maxWait())
	defer cancel()
	stopped := false
	go func() {
		<-stop
		stopped = true
		cancel()
	}()
	l := &looker{}
	w := queue.Waiter{Store: store(), Look: l.look, Override: maxOverride(), OnWait: progress(e.Label)}
	res, err := w.Wait(ctx, e)
	if stopped {
		return 130
	}
	if err == nil {
		if res.Waited >= time.Second {
			fmt.Fprintf(os.Stderr, "[chill] your turn after %s\n", round(res.Waited))
		}
		remember(e.Label, res, "agent")
	}
	return 0
}

// chillPath is how an agent's shell can call chill, whatever its PATH.
func chillPath() string {
	path, _ := os.Executable()
	link := home() + "/bin/chill"
	if _, err := os.Stat(link); err == nil {
		path = link
	}
	if h, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, h+"/") {
		path = "~" + path[len(h):]
	}
	if strings.ContainsAny(path, " \t'\"$`\\") {
		return "chill"
	}
	return path
}

// behind describes what a command waits for, the longest-running first.
func behind(holders []queue.Holder) string {
	var names []string
	for _, h := range holders {
		if h.Small || h.Stuck {
			continue
		}
		about := []string{}
		if h.From != "" {
			about = append(about, h.From)
		}
		if h.For >= time.Second {
			about = append(about, "for "+round(h.For).String())
		}
		name := h.Label
		if len(about) > 0 {
			name += " (" + strings.Join(about, ", ") + ")"
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return "other builds in line"
	}
	return strings.Join(names, "; ")
}
