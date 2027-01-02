package detect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An agent often stops its own stuck build and starts it again in one command.
func TestStopsFindsTheProcessesACommandKillsFirst(t *testing.T) {
	stuck := Proc{PID: 38689, Args: "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild test-without-building -only-testing:AppTests/ShopTests"}
	other := Proc{PID: 77, Args: "/Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild -scheme band build"}
	cases := []struct {
		command      string
		stuck, other bool
	}{
		{"kill 38689 38688 2>/dev/null; sleep 1; xcodebuild build", true, false},
		{"kill -9 38689 && xcodebuild build", true, false},
		{"kill -s TERM 38689; xcodebuild build", true, false},
		{`P=$(pgrep -f "xcodebuild test-without-building.*ShopTests"); [ -n "$P" ] && kill $P; sleep 1; xcodebuild build`, true, false},
		{`kill "$(pgrep -f ShopTests)"; xcodebuild build`, true, false},
		{`pkill -f "AppTests/ShopTests"; xcodebuild build`, true, false},
		{`pgrep -f ShopTests | xargs kill -9; xcodebuild build`, true, false},
		{"killall xcodebuild; xcodebuild build", true, true},
		{"pkill xcodebuild; xcodebuild build", true, true},
		// Nothing is stopped here.
		{"kill -0 38689; xcodebuild build", false, false},
		{`pgrep -f ShopTests; xcodebuild build`, false, false},
		{"xcodebuild build; kill 38689", false, false}, // only after the build
		{"kill $!; xcodebuild build", false, false},
		{"pkill -f node; xcodebuild build", false, false},
	}
	for _, c := range cases {
		s := Stops(c.command)
		if got := s.Hits(stuck); got != c.stuck {
			t.Errorf("%s\n\tstops the stuck build: %v, want %v", c.command, got, c.stuck)
		}
		if got := s.Hits(other); got != c.other {
			t.Errorf("%s\n\tstops another build: %v, want %v", c.command, got, c.other)
		}
	}
}

func TestOneOrTwoNamedTestFilesAreSmall(t *testing.T) {
	small := []string{
		"pytest tests/test_sleep.py",
		"python -m pytest tests/test_sleep.py::test_night -q -x",
		"python3 -m pytest -k night tests/test_a.py tests/test_b.py",
		"npx jest src/cart.test.ts",
		"npx vitest run src/a.spec.tsx src/b.spec.tsx src/c.spec.tsx",
		"bun test src/cart.test.ts",
		"pytest $DIR/test_a.py",
	}
	for _, c := range small {
		if j, ok := Classify(c); !ok || !j.Small {
			t.Errorf("%s: heavy=%v small=%v, want a small job", c, ok, j.Small)
		}
	}
	big := []string{
		"pytest", "pytest tests", "python -m pytest tests/calories -q -x",
		"pytest a_test.py b_test.py c_test.py d_test.py",
		"pytest tests/test_a.py tests/unit",
		"pytest $FILES", "pytest tests/*.py",
		"npx jest", "npx playwright test e2e/login.spec.ts", "npm test",
		"go test ./internal/queue", "./gradlew test", "xcodebuild test",
		"pytest tests/test_a.py && ./gradlew assembleDebug",
	}
	for _, c := range big {
		if j, ok := Classify(c); !ok || j.Small {
			t.Errorf("%s: heavy=%v small=%v, want a job that isn't small by its text", c, ok, j.Small)
		}
	}
}

func TestJobKnowsItsFolder(t *testing.T) {
	j, _ := ClassifyIn("/work", "cd app && ./gradlew test")
	if j.Dir != "/work/app" {
		t.Errorf("Dir = %q", j.Dir)
	}
	j, _ = ClassifyIn("/work", "cd $SOMEWHERE_UNKNOWN && ./gradlew test")
	if j.Dir != "" {
		t.Errorf("an unknown folder gave %q", j.Dir)
	}
}

const fastfile = `
def signed_ipa
  sh("xcodebuild", "archive", "-quiet")
end

def check_listing
  UI.message("gradle is not run here")
end

platform :ios do
  # Builds with xcodebuild.
  lane :beta do |options|
    ipa = signed_ipa
    upload_to_testflight(ipa: ipa)
  end

  lane :listing do |options|
    if options[:all]
      check_listing
    end
    upload_to_app_store(skip_binary_upload: true, file: "../app/build.gradle.kts")
  end

  lane :ship do
    beta
    listing
  end

  lane :store do
    sh("git fetch origin")
    gym(scheme: "App")
  end

  lane :tag do
    sh("git fetch origin")
  end

  lane :mystery do
    sh(ENV["COMMAND"])
  end
end
`

func TestFastlaneLanesThatOnlyUploadAreNotBuilds(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "fastlane"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fastlane", "Fastfile"), []byte(fastfile), 0o644); err != nil {
		t.Fatal(err)
	}
	for lane, heavy := range map[string]bool{
		"beta": true, "ship": true, "store": true, "mystery": true, "unknown": true,
		"listing": false, "ios listing missing:true": false, "tag": false,
	} {
		if _, ok := ClassifyIn(dir, "fastlane "+lane); ok != heavy {
			t.Errorf("fastlane %s: heavy = %v, want %v", lane, ok, heavy)
		}
	}
	for command, heavy := range map[string]bool{"run google_play_track_version_codes track:beta": false, "run gradle task:assemble": true, "run sh command:x": true} {
		if _, ok := ClassifyIn(dir, "fastlane "+command); ok != heavy {
			t.Errorf("fastlane %s: heavy = %v, want %v", command, ok, heavy)
		}
	}
	if _, ok := ClassifyIn(dir, "bundle exec fastlane deliver --force"); ok {
		t.Error("fastlane deliver only uploads")
	}
	// Without a Fastfile to read, a lane counts as a build.
	if _, ok := ClassifyIn(t.TempDir(), "fastlane listing"); !ok {
		t.Error("an unknown lane must count as a build")
	}
}

func TestStopsSurvivesABadPattern(t *testing.T) {
	s := Stops(`pkill -f "[broken"; xcodebuild build`)
	if s.Hits(Proc{PID: 1, Args: "xcodebuild test"}) {
		t.Error("a pattern that can't be read must match nothing but its own text")
	}
	if !s.Hits(Proc{PID: 1, Args: "x [broken y"}) {
		t.Error("its own text should match")
	}
}

// A command may run several builds: it's small only when all of them are.
func TestJobListsEveryBuildOfACommand(t *testing.T) {
	for command, want := range map[string]string{
		"go build ./... && go test ./...":       "go:go build ./...|go:go test ./...",
		"go test ./a && ./gradlew assemble":     "go:go test ./a|android:gradlew assemble",
		"go test ./a; echo done":                "go:go test ./a",
		"npm test && npm test -- --watch=false": "",
	} {
		job, heavy := ClassifyIn("", command)
		if !heavy {
			t.Errorf("%q isn't a build", command)
			continue
		}
		var got []string
		for _, p := range job.Parts {
			got = append(got, p.Kind+":"+p.Label)
		}
		if want != "" && strings.Join(got, "|") != want {
			t.Errorf("%q: parts = %q, want %q", command, strings.Join(got, "|"), want)
		}
	}
}
