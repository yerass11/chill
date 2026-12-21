package detect

import (
	"path/filepath"
	"regexp"
	"strings"
)

var simulatorID = regexp.MustCompile(`[0-9A-Fa-f]{8}(-[0-9A-Fa-f]{4}){3}-[0-9A-Fa-f]{12}`)

// DeviceUse lists the simulators and emulators a command works with, so that
// chill tidy keeps the ones an agent is using: "ios:id=…", "android:serial",
// or "ios:*" and "android:*" when it doesn't say which.
func DeviceUse(command string) []string {
	var out []string
	add := func(d string) { out = appendUnique(out, d) }
	for _, seg := range splitCommands(command) {
		env := map[string]string{}
		words, _ := stripPrefixes(seg, env)
		if len(words) == 0 {
			continue
		}
		args := words[1:]
		switch strings.ToLower(strings.Trim(filepath.Base(words[0]), `"${}`)) {
		case "simctl":
			switch firstPlain(args) {
			case "", "list", "help", "shutdown", "delete", "erase", "create", "runtime":
				continue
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
				continue
			}
			if serial == "" {
				serial = "*"
			}
			add("android:" + serial)
		case "maestro":
			add("ios:*")
			add("android:*")
		}
	}
	return out
}

func iosIn(args []string) string {
	if id := simulatorID.FindString(strings.Join(args, " ")); id != "" {
		return "ios:id=" + strings.ToUpper(id)
	}
	return "ios:*"
}
