package detect

import (
	"reflect"
	"strings"
	"testing"
)

const psSample = `
    1     0 /sbin/launchd
  100     1 /Applications/Claude.app/Contents/MacOS/claude
  200   100 /bin/zsh -c xcodebuild -scheme App -destination platform=iOS Simulator,name=iPhone 17 test
  201   200 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild -scheme App -destination platform=iOS Simulator,name=iPhone 17 test
  202   201 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild -some-child
  300   100 /bin/zsh -c ./gradlew connectedDebugAndroidTest
  301   300 /usr/bin/java -Xmx64m -classpath /p/gradle/wrapper/gradle-wrapper.jar org.gradle.wrapper.GradleWrapperMain connectedDebugAndroidTest
  400     1 /usr/bin/java -Xmx2g org.gradle.launcher.daemon.bootstrap.GradleDaemon 8.14
  500   100 /usr/bin/xcodebuild -version
  600   100 /usr/bin/swift-build -c release
`

// fakeInfo returns argv and environment the way the real reader would: argv
// exactly, without the lossy joining that ps does.
func fakeInfo(pid int) ([]string, map[string]string) {
	switch pid {
	case 201:
		return []string{"/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild", "-scheme", "App", "-destination", "platform=iOS Simulator,name=iPhone 17", "test"}, nil
	case 301:
		return []string{"/usr/bin/java", "-Xmx64m", "-classpath", "/p/gradle/wrapper/gradle-wrapper.jar", "org.gradle.wrapper.GradleWrapperMain", "connectedDebugAndroidTest"},
			map[string]string{"ANDROID_SERIAL": "emulator-5554"}
	}
	return nil, nil
}

func TestParsePS(t *testing.T) {
	procs := ParsePS(psSample)
	if len(procs) != 10 {
		t.Fatalf("got %d processes, want 10", len(procs))
	}
	if procs[2] != (Proc{PID: 200, PPID: 100, Args: "/bin/zsh -c xcodebuild -scheme App -destination platform=iOS Simulator,name=iPhone 17 test"}) {
		t.Errorf("procs[2] = %+v", procs[2])
	}
}

func TestRunningBuildsAreTopLevelHeavyProcesses(t *testing.T) {
	builds := RunningBuilds(ParsePS(psSample), fakeInfo)
	var got []string
	for _, b := range builds {
		got = append(got, b.Kind+" "+strings.Join(b.Devices, ","))
	}
	want := []string{"ios ios:name=iPhone 17", "android android:emulator-5554", "swift "}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("builds = %q, want %q", got, want)
	}
	if builds[0].PID != 201 || builds[1].PID != 301 {
		t.Errorf("pids = %d, %d", builds[0].PID, builds[1].PID)
	}
}

func TestDescendsFrom(t *testing.T) {
	tree := NewTree(ParsePS(psSample))
	if !tree.DescendsFrom(202, 100) {
		t.Error("202 should descend from 100")
	}
	if tree.DescendsFrom(400, 100) {
		t.Error("the daemon does not descend from 100")
	}
	if tree.DescendsFrom(100, 100) {
		t.Error("a process does not descend from itself")
	}
}

func TestAgentOfSkipsShells(t *testing.T) {
	procs := ParsePS(psSample + "  700   100 /bin/sh -c chill hook\n  701   700 /bin/bash ./hook.sh\n")
	if got := NewTree(procs).AgentOf(701); got != 100 {
		t.Errorf("AgentOf(701) = %d, want 100", got)
	}
}
