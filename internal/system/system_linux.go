package system

import (
	"os"
	"strconv"
	"strings"
)

// Info returns a process's exact argv and environment (only for processes of
// the same user).
func Info(pid int) ([]string, map[string]string) {
	dir := "/proc/" + strconv.Itoa(pid) + "/"
	raw, err := os.ReadFile(dir + "cmdline")
	if err != nil {
		return nil, nil
	}
	env := map[string]string{}
	if e, err := os.ReadFile(dir + "environ"); err == nil {
		for _, kv := range parseNulList(e) {
			if k, v, ok := strings.Cut(kv, "="); ok {
				env[k] = v
			}
		}
	}
	return parseNulList(raw), env
}

// ReadMachine reads memory. Heat is unknown on Linux.
func ReadMachine() Machine {
	m := Machine{FreePercent: -1, Heat: -1}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		m.MemoryBytes, m.FreePercent = parseMeminfo(string(b))
	}
	return m
}
