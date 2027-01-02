package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/queue"
)

type runOpts struct {
	label   string
	devices []string
}

// splitRunArgs reads chill run's options, up to "--" or the first word that
// isn't an option.
func splitRunArgs(args []string) (runOpts, []string, error) {
	var o runOpts
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--":
			return o, args[i+1:], nil
		case "--label", "--device":
			if i+1 >= len(args) {
				return o, nil, fmt.Errorf("%s needs a value", a)
			}
			if a == "--label" {
				o.label = args[i+1]
			} else {
				o.devices = append(o.devices, args[i+1])
			}
			i++
		default:
			return o, args[i:], nil
		}
	}
	return o, nil, nil
}

func cmdRun(args []string) int {
	opts, argv, err := splitRunArgs(args)
	if err != nil || len(argv) == 0 {
		if err == nil {
			err = errors.New("no command to run")
		}
		fmt.Fprintf(os.Stderr, "chill run: %v\nUsage: chill run [--label TEXT] [--device ID] -- CMD [ARGS...]\n", err)
		return 2
	}
	// Already inside a chill run (a script run by chill that calls chill again),
	// or switched off: run at once.
	if disabled() || os.Getenv("CHILL_JOB") != "" {
		return runChild(argv, "")
	}

	dir, _ := os.Getwd()
	job, _ := detect.ClassifyIn(dir, shellJoin(argv))
	if opts.label == "" {
		opts.label = job.Label
	}
	if opts.label == "" {
		opts.label = shellJoin(argv)
	}
	l := &looker{}
	devices := l.canon(append(opts.devices, job.Devices...))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	pid := os.Getpid()
	w := queue.Waiter{Store: store(), Look: l.look, Override: maxOverride(), OnWait: progress(opts.label)}
	res, err := w.Wait(ctx, queue.Entry{PID: pid, Owner: pid, Pinned: true, Kind: job.Kind, Label: opts.label, Devices: devices, From: project(dir)})
	interrupted := ctx.Err() != nil // checked before stop(), which cancels ctx
	stop()
	if interrupted {
		return 130
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "[chill] can't use the queue (%v); running now\n", err)
	}
	if res.Waited >= time.Second {
		fmt.Fprintf(os.Stderr, "[chill] your turn after %s\n", round(res.Waited))
	}
	if err == nil {
		remember(opts.label, res, "run")
	}
	code := runChild(argv, strconv.Itoa(res.ID))
	// Free the place at once rather than when the next waiter notices we're gone.
	_ = store().Update(func(s *queue.State) error {
		queue.Remove(s, res.ID)
		return nil
	})
	return code
}

// progress prints a line when the wait starts and when the position changes,
// and otherwise at most every 30 seconds.
func progress(label string) func(queue.Status) {
	lastPos, lastAt := -1, time.Time{}
	return func(st queue.Status) {
		if st.Position == lastPos && time.Since(lastAt) < 30*time.Second {
			return
		}
		lastPos, lastAt = st.Position, time.Now()
		fmt.Fprintf(os.Stderr, "[chill] %s waits: #%d in line, %d of %d running (%s), behind %s. See: chill status\n",
			label, st.Position, st.Active, st.Limit, st.Reason, behind(st.Holders))
	}
}

// runChild runs argv with the terminal and passes signals on; it returns the
// exit code to use.
func runChild(argv []string, jobID string) int {
	c := exec.Command(argv[0], argv[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = os.Environ()
	if jobID != "" {
		c.Env = append(c.Env, "CHILL_JOB="+jobID)
	}
	if err := c.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "chill run: %v\n", err)
		return 127
	}
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	go func() {
		for s := range sigs {
			_ = c.Process.Signal(s)
		}
	}()
	err := c.Wait()
	signal.Stop(sigs)
	close(sigs)
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

func round(d time.Duration) time.Duration { return d.Round(time.Second) }
