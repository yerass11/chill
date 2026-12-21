package detect

import (
	"reflect"
	"testing"
)

func TestDeviceUse(t *testing.T) {
	const id = "7518A1E0-1D37-44DC-9146-0123456789AB"
	cases := []struct {
		command string
		want    []string
	}{
		{"xcrun simctl launch " + id + " com.app", []string{"ios:id=" + id}},
		{"xcrun simctl io booted screenshot a.png", []string{"ios:*"}},
		{"xcrun simctl list devices", nil},
		{"xcrun simctl shutdown " + id, nil},
		{"adb -s emulator-5554 shell input tap 1 2", []string{"android:emulator-5554"}},
		{"cd app && ~/Library/Android/sdk/platform-tools/adb install a.apk", []string{"android:*"}},
		{"ANDROID_SERIAL=emulator-5556 adb logcat -d", []string{"android:emulator-5556"}},
		{"$ADB shell dumpsys", []string{"android:*"}},
		{"adb devices -l", nil},
		{"adb -s emulator-5554 emu kill", nil},
		{"maestro test flow.yaml", []string{"ios:*", "android:*"}},
		{"idb ui tap --udid " + id + " 1 2", []string{"ios:id=" + id}},
		{"grep simctl README.md", nil},
		{"ls -la", nil},
	}
	for _, c := range cases {
		if got := DeviceUse(c.command); !reflect.DeepEqual(got, c.want) {
			t.Errorf("DeviceUse(%q) = %q, want %q", c.command, got, c.want)
		}
	}
}
