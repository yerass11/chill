package detect

import (
	"reflect"
	"testing"
)

func TestClassifyHeavyCommands(t *testing.T) {
	cases := []struct {
		cmd     string
		kind    string
		devices []string
	}{
		{"xcodebuild -scheme App build", "ios", nil},
		{"cd ios && xcodebuild -scheme App -destination 'platform=iOS Simulator,name=iPhone 17' test", "ios", []string{"ios:name=iPhone 17"}},
		{`xcodebuild test -destination "id=3CFF3FDA-E0AD-4327-9140-D6666590925B"`, "ios", []string{"ios:id=3CFF3FDA-E0AD-4327-9140-D6666590925B"}},
		{"xcodebuild -destination 'generic/platform=iOS Simulator' build", "ios", nil},
		{"xcrun xcodebuild -scheme App build | xcbeautify", "ios", nil},
		{"./gradlew assembleDebug", "android", nil},
		{"./gradlew :app:connectedDebugAndroidTest", "android", []string{"android:*"}},
		{"ANDROID_SERIAL=emulator-5556 ./gradlew installDebug", "android", []string{"android:emulator-5556"}},
		{"gradle build --no-daemon", "android", nil},
		{"swift build -c release", "swift", nil},
		{"swift test", "swift", nil},
		{"flutter build apk", "flutter", nil},
		{"fastlane ios beta", "fastlane", nil},
		{"npx react-native run-android", "react-native", nil},
		{"npx expo run:ios", "expo", nil},
		{"FOO=1 time nice -n 10 ./gradlew test", "android", nil},
	}
	for _, c := range cases {
		job, ok := Classify(c.cmd)
		if !ok {
			t.Errorf("Classify(%q) = not heavy, want heavy %s", c.cmd, c.kind)
			continue
		}
		if job.Kind != c.kind {
			t.Errorf("Classify(%q).Kind = %q, want %q", c.cmd, job.Kind, c.kind)
		}
		if !reflect.DeepEqual(job.Devices, c.devices) {
			t.Errorf("Classify(%q).Devices = %v, want %v", c.cmd, job.Devices, c.devices)
		}
	}
}

func TestClassifyLightCommands(t *testing.T) {
	for _, cmd := range []string{
		"ls -la",
		"git status && git diff",
		"xcodebuild -version",
		"xcodebuild -list -project App.xcodeproj",
		"xcodebuild -showBuildSettings -scheme App",
		"./gradlew --stop",
		"./gradlew --version",
		"swift package resolve",
		"flutter pub get",
		"fastlane lanes",
		"echo xcodebuild build",
		"grep -r gradlew .",
		"pod install",
		"",
	} {
		if job, ok := Classify(cmd); ok {
			t.Errorf("Classify(%q) = heavy %+v, want light", cmd, job)
		}
	}
}

func TestClassifyLabelIsShortCommand(t *testing.T) {
	job, _ := Classify("cd ios && xcodebuild -scheme App -destination 'platform=iOS Simulator,name=iPhone 17' test")
	if job.Label != "xcodebuild -scheme App -destination platform=iOS Simulator,name=iPhone 17 test" {
		t.Errorf("Label = %q", job.Label)
	}
}

// Agents add redirections to almost every command. They aren't part of what
// runs: 2>&1 must not end the command, and a redirect's target isn't a word.
func TestClassifyIgnoresRedirections(t *testing.T) {
	cases := []struct {
		cmd     string
		label   string
		devices []string
	}{
		{"swift build 2>&1", "swift build", nil},
		{"swift build 2>&1 | tail -20", "swift build", nil},
		{"swift build >> build.log 2>&1", "swift build", nil},
		{"swift build &> build.log", "swift build", nil},
		{"swift build >build.log 2>/dev/null", "swift build", nil},
		{"xcodebuild -scheme App build 2>/dev/null | xcbeautify", "xcodebuild -scheme App build", nil},
		{"ls 2>&1 && ./gradlew installDebug > build.log 2>&1", "gradlew installDebug", []string{"android:*"}},
		{"swift build & echo started", "swift build", nil},
	}
	for _, c := range cases {
		job, ok := Classify(c.cmd)
		if !ok {
			t.Errorf("Classify(%q) = not heavy, want heavy", c.cmd)
			continue
		}
		if job.Label != c.label {
			t.Errorf("Classify(%q).Label = %q, want %q", c.cmd, job.Label, c.label)
		}
		if !reflect.DeepEqual(job.Devices, c.devices) {
			t.Errorf("Classify(%q).Devices = %v, want %v", c.cmd, job.Devices, c.devices)
		}
	}
}
