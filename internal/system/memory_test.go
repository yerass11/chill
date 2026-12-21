package system

import (
	"encoding/binary"
	"os"
	"testing"
)

const vmStat = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                     6731.
Pages active:                                 450585.
Pages speculative:                              5703.
Pages wired down:                             245170.
Pages purgeable:                               14720.
"Translation faults":                     2473665200.
File-backed pages:                            293543.
Anonymous pages:                              606033.
Pages occupied by compressor:                 362671.
`

// Memory a new build can take without pushing others out: free pages, pages
// apps marked as disposable, and cached files. Compressed memory and pages in
// use don't count, unlike in kern.memorystatus_level.
func TestParseVMStat(t *testing.T) {
	want := uint64(6731+14720+293543) * 16384
	if got := parseVMStat(vmStat); got != want {
		t.Errorf("parseVMStat = %d, want %d", got, want)
	}
	if got := parseVMStat("nonsense"); got != 0 {
		t.Errorf("parseVMStat(nonsense) = %d, want 0 (unknown)", got)
	}
}

func TestParseSwapUsage(t *testing.T) {
	raw := make([]byte, 32)
	binary.LittleEndian.PutUint64(raw, 12<<30)
	binary.LittleEndian.PutUint64(raw[8:], 2<<30)
	binary.LittleEndian.PutUint64(raw[16:], 10<<30)
	if got := parseSwapUsage(raw); got != 10<<30 {
		t.Errorf("parseSwapUsage = %d", got)
	}
	if got := parseSwapUsage(nil); got != 0 {
		t.Errorf("parseSwapUsage(nil) = %d", got)
	}
}

func TestParseMeminfoMemory(t *testing.T) {
	avail, swap := parseMeminfoMemory("MemTotal: 16000 kB\nMemAvailable: 4000 kB\nSwapTotal: 8000 kB\nSwapFree: 5000 kB\n")
	if avail != 4000*1024 || swap != 3000*1024 {
		t.Errorf("avail=%d swap=%d", avail, swap)
	}
}

// The test's own process has a footprint; one that doesn't exist has none.
func TestMemoryOfAProcess(t *testing.T) {
	if got := Memory(os.Getpid()); got < 1<<20 || got > 4<<30 {
		t.Errorf("Memory(self) = %d", got)
	}
	if got := Memory(1 << 30); got != 0 {
		t.Errorf("Memory(no such process) = %d", got)
	}
}
