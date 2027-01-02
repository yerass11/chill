package detect

import (
	"path/filepath"
	"slices"
	"strings"
)

// Switch is a simulator or an emulator that a command turns on or off.
type Switch struct {
	// "ios:id=…", "ios:name=…", "android:avd=…", "android:emulator-5554", or
	// "ios:?…" and "android:?…" for one whose name only the shell knows.
	// "ios:*" is all of them when they go off, and when one goes on: the last one
	// used, if none is on yet.
	Device string
	On     bool
	// Guess: it's in a script and its name is unknown, so maybe it's a device
	// that is on already.
	Guess bool
}

// Unknown reports a device whose name only the shell knows.
func Unknown(device string) bool {
	_, name, _ := strings.Cut(device, ":")
	return strings.HasPrefix(name, "?")
}

// SwitchesIn lists the devices that a command run in dir turns on and off, in
// order. Tests turn on the simulators they run on.
func SwitchesIn(dir, command string) []Switch {
	var out []Switch
	newPlace(dir).walk(command, func(at *place, words []string, env map[string]string) {
		turn := func(on bool, device string) {
			_, script := at.vars["0"]
			out = append(out, Switch{Device: device, On: on, Guess: script && Unknown(device)})
		}
		args := words[1:]
		switch program(words[0]) {
		case "simctl":
			if len(args) == 0 || strings.HasPrefix(args[0], "-") { // --set: other devices
				return
			}
			name := firstPlain(args[1:])
			if name == "" {
				return
			}
			switch args[0] {
			case "boot":
				turn(true, at.device("ios:", name))
			case "bootstatus":
				if slices.ContainsFunc(args[1:], func(a string) bool { return strings.HasPrefix(a, "-") && strings.Contains(a, "b") }) {
					turn(true, at.device("ios:", name))
				}
			case "shutdown", "delete":
				if name == "all" {
					turn(false, "ios:*")
				} else {
					turn(false, at.device("ios:", name))
				}
			}
		case "open":
			if !slices.ContainsFunc(args, func(a string) bool { return a == "Simulator" || strings.HasSuffix(a, "Simulator.app") }) {
				return
			}
			device := "ios:*"
			if i := slices.Index(args, "-CurrentDeviceUDID"); i >= 0 && i+1 < len(args) {
				device = at.device("ios:", args[i+1])
			}
			turn(true, device)
		case "emulator":
			avd := ""
			for i, a := range args {
				if a == "-avd" && i+1 < len(args) {
					avd = args[i+1]
				} else if strings.HasPrefix(a, "@") && len(a) > 1 {
					avd = a[1:]
				}
			}
			if avd == "" {
				return
			}
			device := at.device("android:", avd)
			if slices.Contains(args, "-read-only") { // runs beside another one with the same AVD
				device = "android:?" + strings.TrimPrefix(device, "android:avd=")
			}
			turn(true, device)
		case "adb":
			serial := env["ANDROID_SERIAL"]
			if len(args) > 1 && args[0] == "-s" {
				serial, args = args[1], args[2:]
			}
			if len(args) > 1 && args[0] == "emu" && args[1] == "kill" {
				if serial = at.expand(serial); serial == "" || strings.Contains(serial, "$") {
					serial = "?" + serial
				}
				turn(false, "android:"+serial)
			}
		default:
			kind, w, _ := classifySegment(words)
			if kind != "ios" || !in(program(w[0]), "xcodebuild") || !(slices.Contains(w, "test") || slices.Contains(w, "test-without-building")) {
				return
			}
			for _, d := range destinations(w[1:]) {
				if p := d["platform"]; p != "" && !strings.Contains(p, "Simulator") {
					continue // the Mac, or a real device
				}
				if id := d["id"]; id != "" { // maybe a real device, if no platform says so
					turn(true, strings.Replace(at.device("ios:", id), "ios:name=", "ios:id=", 1))
				} else if name := d["name"]; name != "" {
					turn(true, at.device("ios:", name))
				}
			}
		}
	})
	return out
}

// program is the name of a command, also when it is kept in a variable: $ADB.
func program(word string) string {
	return strings.ToLower(strings.Trim(filepath.Base(word), `"${}`))
}

// device names a simulator or an emulator the way the rest of chill does.
func (at *place) device(platform, word string) string {
	name := at.expand(word)
	if file, ok := strings.CutPrefix(name, "$"+fileMark); ok {
		return platform + "?" + file
	}
	if strings.ContainsAny(name, "$`") {
		return platform + "?" + word
	}
	if platform == "android:" {
		return platform + "avd=" + name
	}
	if simulatorID.FindString(name) == name {
		return platform + "id=" + strings.ToUpper(name)
	}
	return platform + "name=" + name
}
