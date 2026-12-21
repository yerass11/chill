package system

import (
	"encoding/binary"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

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
	if out, err := exec.Command("/usr/bin/vm_stat").Output(); err == nil {
		m.Available = parseVMStat(string(out))
	}
	if raw, err := unix.SysctlRaw("vm.swapusage"); err == nil {
		m.Swap = parseSwapUsage(raw)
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

// Memory is a process's footprint in bytes, the number Activity Monitor shows:
// it includes memory macOS has compressed or moved to swap. It is 0 for
// processes of other users and ones that are gone.
func Memory(pid int) uint64 {
	const (
		pidRusage     = 9 // PROC_INFO_CALL_PIDRUSAGE, what proc_pid_rusage calls
		rusageInfoV2  = 2
		footprintAt   = 16 + 7*8 // ri_phys_footprint: after the UUID and seven counters
		rusageMaxSize = 512
	)
	var buf [rusageMaxSize]byte
	_, _, errno := syscall.Syscall6(unix.SYS_PROC_INFO, pidRusage, uintptr(pid), rusageInfoV2, 0, uintptr(unsafe.Pointer(&buf[0])), 0)
	if errno != 0 {
		return 0
	}
	return binary.LittleEndian.Uint64(buf[footprintAt:])
}
