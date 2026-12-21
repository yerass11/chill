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
		m.Available, m.Swap = parseMeminfoMemory(string(b))
	}
	return m
}

// Memory is a process's resident memory in bytes, plus what it has in swap; 0
// when it can't be read.
func Memory(pid int) uint64 {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return 0
	}
	var kb uint64
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && (f[0] == "VmRSS:" || f[0] == "VmSwap:") {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			kb += n
		}
	}
	return kb * 1024
}
