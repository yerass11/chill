package detect

import (
	"regexp"
	"strings"
)

var simulatorID = regexp.MustCompile(`[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}`)

// DeviceUse lists the simulators and emulators a command works with, so that
// chill tidy keeps the ones an agent is using: "ios:id=…", "android:serial",
// or "ios:*" and "android:*" when it doesn't say which.
func DeviceUse(command string) []string { return DeviceUseIn("", command) }

// DeviceUseIn is DeviceUse for a command that will run in dir. It follows
// variables, files with an id in them, loops and scripts.
func DeviceUseIn(dir, command string) []string {
	var out []string
	add := func(d string) { out = appendUnique(out, d) }
	newPlace(dir).walk(command, func(at *place, words []string, env map[string]string) {
		args := make([]string, len(words)-1)
		for i, w := range words[1:] {
			args[i] = at.expand(w)
		}
		switch program(words[0]) {
		case "simctl":
			switch firstPlain(args) {
			case "", "list", "help", "shutdown", "delete", "erase", "create", "runtime":
				return
			}
			add(iosIn(args))
		case "idb", "axe":
			add(iosIn(args))
		case "adb":
			serial := env["ANDROID_SERIAL"]
			if len(args) > 1 && args[0] == "-s" {
				serial, args = args[1], args[2:]
			}
			switch firstPlain(args) {
			case "", "devices", "start-server", "kill-server", "version", "help", "emu":
				return
			}
			if serial = at.expand(serial); serial == "" || strings.Contains(serial, "$") {
				serial = "*"
			}
			add("android:" + serial)
		case "maestro":
			add("ios:*")
			add("android:*")
		}
	})
	return out
}

func iosIn(args []string) string {
	if id := simulatorID.FindString(strings.Join(args, " ")); id != "" {
		return "ios:id=" + strings.ToUpper(id)
	}
	return "ios:*"
}

// Simulator names a simulator the way the rest of chill does, by its id or its
// name; "ios:*" when there is neither.
func Simulator(name string) string {
	if name == "" {
		return "ios:*"
	}
	return newPlace("").device("ios:", name)
}
