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

const psOtherStacks = `
  100     1 /Applications/Claude.app/Contents/MacOS/claude
  700   100 /bin/zsh -c cargo build
  701   700 /Users/u/.cargo/bin/cargo build
  702   701 /Users/u/.rustup/toolchains/stable/bin/rustc --crate-name app
  710   100 node /p/node_modules/.bin/../jest/bin/jest.js
  720   100 node /opt/homebrew/bin/npm run build
  721   720 sh -c next build
  722   721 node /p/node_modules/next/dist/bin/next build
  730   100 /usr/bin/python3 -m pytest
  740   100 /usr/bin/java -classpath /m/boot/plexus-classworlds.jar -Dclassworlds.conf=/m/bin/m2.conf org.codehaus.plexus.classworlds.launcher.Launcher test
  750   100 docker build .
  760   100 node /p/node_modules/jest/bin/jest.js --watch
  770   100 node /p/node_modules/next/dist/bin/next dev
  780   100 /p/.venv/bin/python /p/.venv/bin/pytest -x
  790   100 node /p/node_modules/.bin/vitest watch
  800   100 node /opt/homebrew/bin/claude
`

func TestRunningBuildsSeesOtherStacks(t *testing.T) {
	builds := RunningBuilds(ParsePS(psOtherStacks), func(int) ([]string, map[string]string) { return nil, nil })
	var got []string
	for _, b := range builds {
		got = append(got, b.Kind)
	}
	want := []string{"rust", "web", "python", "jvm", "docker", "python"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("kinds = %q, want %q", got, want)
	}
	if len(builds) > 1 && builds[1].PID != 722 {
		t.Errorf("npm run build counted at pid %d, want its next build child 722", builds[1].PID)
	}
}

func TestCommandWords(t *testing.T) {
	cases := map[string]string{
		"node /p/node_modules/.bin/jest -i":                                                    "jest -i",
		"node /p/node_modules/@playwright/test/cli.js test":                                    "playwright test",
		"/usr/local/bin/node --max-old-space-size=4096 /p/node_modules/vite/bin/vite.js build": "vite build",
		"/p/.venv/bin/python3.12 /p/.venv/bin/tox -e py":                                       "tox -e py",
		"/usr/bin/java -cp x org.codehaus.plexus.classworlds.launcher.Launcher -q test":        "mvn -q test",
		"/usr/bin/java -jar app.jar":                                                           "/usr/bin/java -jar app.jar",
		"cargo build":                                                                          "cargo build",
	}
	for in, want := range cases {
		if got := strings.Join(commandWords(strings.Fields(in)), " "); got != want {
			t.Errorf("commandWords(%q) = %q, want %q", in, got, want)
		}
	}
}

// Watchers and servers people leave running in a terminal never hold a place:
// package scripts and JS test runners may be in watch mode, expo run keeps
// Metro running after its build, and Maven server goals never end.
const psLongRunning = `
  100     1 /bin/zsh
  600   100 node /opt/homebrew/bin/npm test
  601   600 sh -c jest --watch
  602   601 node /p/node_modules/.bin/jest --watch
  610   100 node /opt/homebrew/bin/npm test
  611   610 sh -c vitest
  612   611 node /p/node_modules/.bin/vitest
  620   100 node /p/node_modules/.bin/vitest
  630   100 node /p/node_modules/.bin/webpack -w
  640   100 /usr/bin/java -cp x org.codehaus.plexus.classworlds.launcher.Launcher spring-boot:run
  650   100 node /opt/homebrew/lib/node_modules/npm/bin/npx-cli.js expo run:ios
`

func TestRunningBuildsSkipsWatchersAndServers(t *testing.T) {
	builds := RunningBuilds(ParsePS(psLongRunning), func(int) ([]string, map[string]string) { return nil, nil })
	if len(builds) != 0 {
		t.Errorf("builds = %+v, want none", builds)
	}
}
