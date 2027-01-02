package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
	"github.com/yerass11/chill/internal/memory"
	"github.com/yerass11/chill/internal/queue"
	"github.com/yerass11/chill/internal/system"
)

// looker reads what runs on the machine. It remembers the list of simulators,
// so that "name=iPhone 17" and "id=<UDID>" are seen as the same device.
type looker struct {
	sims   []simulator
	loaded bool
	procs  []detect.Proc // from the last look

	serials map[int]string // of emulators, by process
}

type simulator struct {
	Name, UDID, State, Runtime string
}

func (l *looker) look() (queue.View, queue.Machine) {
	procs, zombies, _ := system.Procs()
	// Tests replace the machine's processes with a fixed list, so that builds
	// running on the developer's computer don't get in their way.
	if path := os.Getenv("CHILL_TEST_PS"); path != "" {
		b, _ := os.ReadFile(path)
		procs = detect.ParsePS(string(b))
	}
	l.procs = procs
	tree := detect.NewTree(procs)
	builds := detect.RunningBuilds(procs, system.Info)
	gradles := 0
	for i := range builds {
		builds[i].Devices = l.canon(builds[i].Devices)
		builds[i].Bytes = memory.TreeSize(procs, builds[i].PID, system.Memory)
		if builds[i].Kind == "android" {
			gradles++
		}
	}
	if gradles > 0 {
		// Gradle builds inside its daemon, which isn't the command's child.
		var working uint64
		for _, h := range l.holders() {
			if h.Kind == memory.Gradle && !h.Idle {
				working += h.Bytes
			}
		}
		for i := range builds {
			if builds[i].Kind == "android" {
				builds[i].Bytes += working / uint64(gradles)
			}
		}
	}
	detect.Measure(procs, builds)
	alive := func(pid int) bool { return system.Alive(pid) && !zombies[pid] }
	return queue.View{Builds: builds, Alive: alive, DescendsFrom: tree.DescendsFrom, Scripts: tree.ShellsRunning}, system.ReadMachine()
}

// holders lists the simulators, emulators and Gradle daemons seen in the last
// look, with the memory they hold.
func (l *looker) holders() []memory.Holder {
	return memory.Find(l.procs, memory.Sources{
		Size: system.Memory,
		Gradle: func(pid int, args string) (bool, time.Time) {
			_, env := system.Info(pid)
			return memory.GradleState(pid, args, env["GRADLE_USER_HOME"])
		},
		Emulator: l.emulatorSerial,
	})
}

// emulatorSerial finds the serial number of a running emulator: in the note
// most emulators leave about themselves, or by asking them through adb.
func (l *looker) emulatorSerial(pid int, avd string) string {
	if s, ok := l.serials[pid]; ok {
		return s
	}
	s := noteOfEmulator(pid)
	if s == "" && avd != "" {
		s = askEmulators(avd)
	}
	if l.serials == nil {
		l.serials = map[int]string{}
	}
	l.serials[pid] = s
	return s
}

// askEmulators asks each running emulator for its AVD. Two emulators may run
// the same one: then nobody can tell them apart, and it returns "".
func askEmulators(avd string) string {
	adb := findADB()
	if adb == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, adb, "devices").Output()
	found := ""
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !strings.HasPrefix(f[0], "emulator-") || f[1] != "device" {
			continue
		}
		name, err := exec.CommandContext(ctx, adb, "-s", f[0], "emu", "avd", "name").Output()
		first, _, _ := strings.Cut(string(name), "\n")
		if err != nil || strings.TrimSpace(first) != avd {
			continue
		}
		if found != "" {
			return ""
		}
		found = f[0]
	}
	return found
}

func noteOfEmulator(pid int) string {
	dirs := []string{filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "avd", "running")}
	if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, "Library", "Caches", "TemporaryItems", "avd", "running"),
			filepath.Join(h, ".android", "avd", "running"))
	}
	for _, dir := range dirs {
		b, err := os.ReadFile(filepath.Join(dir, "pid_"+strconv.Itoa(pid)+".ini"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			if port, ok := strings.CutPrefix(line, "port.serial="); ok {
				return "emulator-" + strings.TrimSpace(port)
			}
		}
	}
	return ""
}

// canon turns simulator names into UDIDs, so one device has one spelling.
func (l *looker) canon(devices []string) []string {
	var out []string
	for _, d := range devices {
		if name, ok := strings.CutPrefix(d, "ios:name="); ok {
			if udid := l.udidFor(name); udid != "" {
				d = "ios:id=" + udid
			}
		}
		out = append(out, d)
	}
	return out
}

// udidFor picks the simulator xcodebuild would pick for a name: a booted one,
// or else the one with the newest OS.
func (l *looker) udidFor(name string) string {
	l.load()
	var best *simulator
	for i := range l.sims {
		s := &l.sims[i]
		if s.Name != name {
			continue
		}
		if best == nil || s.State == "Booted" && best.State != "Booted" ||
			(s.State == "Booted") == (best.State == "Booted") && newerRuntime(s.Runtime, best.Runtime) {
			best = s
		}
	}
	if best == nil {
		return ""
	}
	return best.UDID
}

// nameOf is the simulator's name for a canonical device, for display.
func (l *looker) nameOf(device string) string {
	if udid, ok := strings.CutPrefix(device, "ios:id="); ok {
		l.load()
		for _, s := range l.sims {
			if s.UDID == udid {
				return s.Name
			}
		}
		return udid
	}
	if device == "android:*" {
		return "all Android devices"
	}
	if serial, ok := strings.CutPrefix(device, "android:"); ok {
		return serial
	}
	return strings.TrimPrefix(device, "ios:name=")
}

func (l *looker) load() {
	if l.loaded {
		return
	}
	l.loaded = true
	l.sims = listSimulators(false)
}

// listSimulators asks simctl for the simulators of this Mac.
func listSimulators(bootedOnly bool) []simulator {
	if runtime.GOOS != "darwin" {
		return nil
	}
	args := []string{"simctl", "list", "devices", "-j"}
	if bootedOnly {
		args = []string{"simctl", "list", "devices", "booted", "-j"}
	}
	out, err := exec.Command("xcrun", args...).Output()
	if err != nil {
		return nil
	}
	var list struct {
		Devices map[string][]struct {
			Name        string `json:"name"`
			UDID        string `json:"udid"`
			State       string `json:"state"`
			IsAvailable bool   `json:"isAvailable"`
		} `json:"devices"`
	}
	if json.Unmarshal(out, &list) != nil {
		return nil
	}
	var sims []simulator
	for rt, devices := range list.Devices {
		for _, d := range devices {
			if d.IsAvailable || d.State == "Booted" {
				sims = append(sims, simulator{Name: d.Name, UDID: d.UDID, State: d.State, Runtime: rt})
			}
		}
	}
	sort.Slice(sims, func(i, j int) bool { return sims[i].Name < sims[j].Name })
	return sims
}

// newerRuntime compares runtime ids such as
// com.apple.CoreSimulator.SimRuntime.iOS-26-5 by their version numbers.
func newerRuntime(a, b string) bool {
	va, vb := runtimeVersion(a), runtimeVersion(b)
	for i := 0; i < len(va) && i < len(vb); i++ {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return len(va) > len(vb)
}

func runtimeVersion(rt string) []int {
	var out []int
	n, in := 0, false
	for _, r := range rt[strings.LastIndexByte(rt, '.')+1:] {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
			in = true
		} else if in {
			out = append(out, n)
			n, in = 0, false
		}
	}
	if in {
		out = append(out, n)
	}
	return out
}
