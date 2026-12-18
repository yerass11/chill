package system

import (
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Info returns a process's exact argv and environment (only for processes of
// the same user).
func Info(pid int) ([]string, map[string]string) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		return nil, nil
	}
	return parseProcArgs2(raw)
}

// ReadMachine reads memory and heat.
func ReadMachine() Machine {
	m := Machine{FreePercent: -1, Heat: -1}
	if v, err := unix.SysctlUint64("hw.memsize"); err == nil {
		m.MemoryBytes = v
	}
	if v, err := unix.SysctlUint32("kern.memorystatus_level"); err == nil {
		m.FreePercent = int(v)
	}
	// The thermal pressure level macOS itself reacts to: 0 nominal, 1 moderate,
	// 2 heavy, 3 trapping, 4 sleeping.
	if out, err := exec.Command("/usr/bin/notifyutil", "-g", "com.apple.system.thermalpressurelevel").Output(); err == nil {
		f := strings.Fields(string(out))
		if len(f) > 0 {
			if n, err := strconv.Atoi(f[len(f)-1]); err == nil {
				m.Heat = n
			}
		}
	}
	return m
}
