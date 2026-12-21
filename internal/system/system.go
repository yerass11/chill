// Package system reads what chill needs from the operating system: processes,
// memory and heat.
package system

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"

	"github.com/yerass11/chill/internal/detect"
)

// Procs lists every process with its parent and arguments, and the zombies:
// processes that ended but that their parent hasn't collected yet.
func Procs() ([]detect.Proc, map[int]bool, error) {
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,stat=,args=").Output()
	if err != nil {
		return nil, nil, err
	}
	procs, zombies := parsePSStat(string(out))
	return procs, zombies, nil
}

// parsePSStat reads `ps -A -o pid=,ppid=,stat=,args=`, setting zombies apart.
func parsePSStat(out string) ([]detect.Proc, map[int]bool) {
	var b strings.Builder
	zombies := map[int]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		if strings.HasPrefix(f[2], "Z") {
			if pid, err := strconv.Atoi(f[0]); err == nil {
				zombies[pid] = true
			}
			continue
		}
		rest := strings.TrimSpace(line)
		for _, x := range f[:3] {
			rest = strings.TrimSpace(strings.TrimPrefix(rest, x))
		}
		b.WriteString(f[0] + " " + f[1] + " " + rest + "\n")
	}
	return detect.ParsePS(b.String()), zombies
}

// Alive reports whether a process exists.
func Alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// Machine is what decides how many builds fit at once.
type Machine struct {
	MemoryBytes uint64 // installed memory
	FreePercent int    // memory still free or easy to free, 0-100; -1 if unknown
	Heat        int    // 0 normal, 1 warm, 2 hot, 3 or more very hot; -1 if unknown
	Available   uint64 // bytes a new build can take without pushing others into swap; 0 if unknown
	Swap        uint64 // bytes in swap
}

// parseVMStat reads macOS's vm_stat: the bytes that are free, disposable or
// only cache files. kern.memorystatus_level also counts memory in active use,
// so it can say "half free" on a Mac that swaps.
func parseVMStat(s string) uint64 {
	var page, pages uint64
	if _, rest, ok := strings.Cut(s, "page size of "); ok {
		page, _ = strconv.ParseUint(strings.Fields(rest)[0], 10, 64)
	}
	for _, line := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch k {
		case "Pages free", "Pages purgeable", "File-backed pages":
			n, _ := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(v), "."), 10, 64)
			pages += n
		}
	}
	return page * pages
}

// parseSwapUsage reads macOS's vm.swapusage: total, available, used.
func parseSwapUsage(raw []byte) uint64 {
	if len(raw) < 24 {
		return 0
	}
	return binary.LittleEndian.Uint64(raw[16:])
}

// parseMeminfoMemory reads Linux's /proc/meminfo: bytes available and in swap.
func parseMeminfoMemory(s string) (avail, swap uint64) {
	kb := map[string]uint64{}
	for _, line := range strings.Split(s, "\n") {
		if f := strings.Fields(line); len(f) >= 2 {
			kb[strings.TrimSuffix(f[0], ":")], _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	if kb["SwapTotal"] > kb["SwapFree"] {
		swap = (kb["SwapTotal"] - kb["SwapFree"]) * 1024
	}
	return kb["MemAvailable"] * 1024, swap
}

// parseProcArgs2 reads the kern.procargs2 buffer of macOS: argc, the executable
// path, padding, argv and then the environment, all NUL-terminated.
func parseProcArgs2(raw []byte) ([]string, map[string]string) {
	if len(raw) < 4 {
		return nil, nil
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]
	// Skip the executable path and the NULs after it.
	if i := bytes.IndexByte(rest, 0); i >= 0 {
		rest = rest[i:]
	}
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}
	parts := bytes.Split(rest, []byte{0})
	var argv []string
	env := map[string]string{}
	for i, p := range parts {
		if i < argc {
			argv = append(argv, string(p))
			continue
		}
		if len(p) == 0 {
			break
		}
		if k, v, ok := strings.Cut(string(p), "="); ok {
			env[k] = v
		}
	}
	return argv, env
}

// parseNulList splits a NUL-separated list, as in /proc/<pid>/cmdline.
func parseNulList(raw []byte) []string {
	var out []string
	for _, p := range bytes.Split(raw, []byte{0}) {
		if len(p) > 0 {
			out = append(out, string(p))
		}
	}
	return out
}

// parseMeminfo reads Linux's /proc/meminfo: total memory in bytes and the
// percentage still available.
func parseMeminfo(s string) (uint64, int) {
	var total, avail uint64
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			avail = n * 1024
		}
	}
	if total == 0 {
		return 0, -1
	}
	return total, int(avail * 100 / total)
}
