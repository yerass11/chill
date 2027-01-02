package detect

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestSwitchesIn(t *testing.T) {
	const (
		a = "3CFF3FDA-E0AD-4327-9140-D6666590925B"
		b = "45FEE83D-59C5-4F35-9A56-B3338694493F"
	)
	dir := t.TempDir()
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("sim", a+"\n")
	write("boot.sh", "#!/bin/bash\nxcrun simctl boot "+b+"\n")
	write("boot-arg.sh", "#!/bin/bash\nxcrun simctl boot \"$1\"\n")
	write("boot-any.sh", "#!/bin/bash\nU=$(pick_one)\nxcrun simctl boot \"$U\"\n")
	on := func(d string) Switch { return Switch{Device: d, On: true} }
	off := func(d string) Switch { return Switch{Device: d} }

	cases := []struct {
		name, command string
		want          []Switch
	}{
		{"by id", "xcrun simctl boot " + a, []Switch{on("ios:id=" + a)}},
		{"by id in small letters", "xcrun simctl boot 3cff3fda-e0ad-4327-9140-d6666590925b", []Switch{on("ios:id=" + a)}},
		{"by name", `xcrun simctl boot "iPhone 17" 2>/dev/null`, []Switch{on("ios:name=iPhone 17")}},
		{"a variable", "U=" + a + "; xcrun simctl boot $U; xcrun simctl bootstatus $U -b", []Switch{on("ios:id=" + a), on("ios:id=" + a)}},
		{"an id kept in a file", "S=" + dir + "; xcrun simctl boot $(cat $S/sim) </dev/null", []Switch{on("ios:id=" + a)}},
		{"the same in quotes", `S=` + dir + `; xcrun simctl boot "$(cat "$S/sim")"`, []Switch{on("ios:id=" + a)}},
		{"a file read into a variable", "U=$(cat sim); xcrun simctl boot $U", []Switch{on("ios:id=" + a)}},
		{"unknown until it runs", "U=$(xcrun simctl create x y z)\nxcrun simctl boot $U", []Switch{on("ios:?$U")}},
		{"three in a loop", "S=" + dir + `/new; for n in A B C; do xcrun simctl create "QR test $n" "iPhone 17" > $S/sim$n; done; for n in A B C; do xcrun simctl boot $(cat $S/sim$n) 2>/dev/null; done; sleep 2`,
			[]Switch{on("ios:?" + dir + "/new/simA"), on("ios:?" + dir + "/new/simB"), on("ios:?" + dir + "/new/simC")}},
		{"with a time limit", `perl -e 'alarm 110; exec @ARGV' xcrun simctl bootstatus ` + a + ` -b > /dev/null`, []Switch{on("ios:id=" + a)}},
		{"waiting isn't booting", "xcrun simctl bootstatus " + a, nil},
		{"restart", "xcrun simctl shutdown " + a + "; sleep 1; xcrun simctl boot " + a, []Switch{off("ios:id=" + a), on("ios:id=" + a)}},
		{"all off", "xcrun simctl shutdown all && xcrun simctl boot " + b, []Switch{off("ios:*"), on("ios:id=" + b)}},
		{"another set of devices", "xcrun simctl --set testing boot " + a, nil},
		{"only asks", "xcrun simctl list devices booted | grep boot", nil},
		{"in a string", `echo "xcrun simctl boot ` + a + `"`, nil},
		{"written into a file", "cat > run.sh <<'EOF'\nxcrun simctl boot " + a + "\nEOF\nchmod +x run.sh", nil},
		{"fed to a shell", "bash <<'EOF'\nxcrun simctl boot " + a + "\nEOF", []Switch{on("ios:id=" + a)}},
		{"python writes it", "python3 - <<'EOF'\nprint('xcrun simctl boot x')\nEOF", nil},
		{"in a script", "bash boot.sh", []Switch{on("ios:id=" + b)}},
		{"in a script, as an argument", "./boot-arg.sh " + a, []Switch{on("ios:id=" + a)}},
		{"unknown in a script", "bash boot-any.sh", []Switch{{Device: "ios:?$U", On: true, Guess: true}}},
		{"bash -c", "bash -c 'xcrun simctl boot " + a + "'", []Switch{on("ios:id=" + a)}},
		{"the Simulator app", "open -a Simulator", []Switch{on("ios:*")}},
		{"the Simulator app by its path", `open -a "$(xcode-select -p)/Applications/Simulator.app" && echo opened`, []Switch{on("ios:*")}},
		{"the Simulator app with a device", "open -a Simulator --args -CurrentDeviceUDID " + a, []Switch{on("ios:id=" + a)}},
		{"another app", "open -a Safari", nil},

		{"tests", "xcodebuild test -scheme App -destination 'platform=iOS Simulator,id=" + a + "'", []Switch{on("ios:id=" + a)}},
		{"tests by name", `xcodebuild -scheme App -destination "platform=iOS Simulator,name=iPhone 17" -quiet test-without-building`, []Switch{on("ios:name=iPhone 17")}},
		{"tests with the id in a file", `xcodebuild test -scheme App -destination "id=$(cat ` + dir + `/sim)"`, []Switch{on("ios:id=" + a)}},
		{"a build alone needs no device", "xcodebuild build -scheme App -destination id=" + a, nil},
		{"building the tests neither", "xcodebuild build-for-testing -scheme App -destination id=" + a, nil},
		{"a real phone", "xcodebuild test -scheme App -destination 'platform=iOS,id=00008140-000123'", nil},
		{"the Mac itself", "xcodebuild test -scheme App -destination 'platform=macOS'", nil},

		{"emulator", "~/Library/Android/sdk/emulator/emulator -avd pixel_35 -no-window > e.log 2>&1 &", []Switch{on("android:avd=pixel_35")}},
		{"emulator by @", "cd x && (nohup $ANDROID_HOME/emulator/emulator @pixel -no-audio > e.log 2>&1 & echo $! > e.pid)", []Switch{on("android:avd=pixel")}},
		{"one more of the same", "emulator -avd pixel -read-only", []Switch{on("android:?pixel")}},
		{"lists them", "emulator -list-avds", nil},
		{"emulator off", "adb -s emulator-5554 emu kill; emulator -avd pixel", []Switch{off("android:emulator-5554"), on("android:avd=pixel")}},
		{"looks for one", `pgrep -fl "emulator -avd pixel"`, nil},
	}
	for _, c := range cases {
		if got := SwitchesIn(dir, c.command); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: SwitchesIn(%q)\n got %+v\nwant %+v", c.name, c.command, got, c.want)
		}
	}
}

// An agent often keeps a device's id in a variable or a file.
func TestDeviceUseFollowsVariables(t *testing.T) {
	const id = "7518A1E0-1D37-44DC-9146-0123456789AB"
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "sim"), []byte(id+"\n"), 0o600)
	for _, command := range []string{
		"U=" + id + "\nxcrun simctl launch $U com.app",
		"xcrun simctl io $(cat sim) screenshot a.png",
		`S=` + dir + `; D="$(cat $S/sim)"; xcrun simctl install "$D" a.app`,
	} {
		if got := DeviceUseIn(dir, command); !reflect.DeepEqual(got, []string{"ios:id=" + id}) {
			t.Errorf("DeviceUseIn(%q) = %q", command, got)
		}
	}
}
