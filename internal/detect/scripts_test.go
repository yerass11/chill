package detect

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
)

// Loops, conditions and wrappers run the build just the same.
func TestClassifySeesBuildsInsideShellSyntax(t *testing.T) {
	for _, c := range []struct{ cmd, kind, label string }{
		{"for i in 1 2; do ./gradlew test; done", "android", "gradlew test"},
		{"for i in 1 2; do npm run build; done", "script", "npm run build"},
		{"while true; do FOO=1 swift test; done", "swift", "swift test"},
		{"if true; then swift build; fi", "swift", "swift build"},
		{"if ! swift build; then echo failed; fi", "swift", "swift build"},
		{"if true; then ls; else swift build; fi", "swift", "swift build"},
		{"{ swift build; } 2>&1 | tail -5", "swift", "swift build"},
		{`bash -c "cd app && swift test"`, "swift", "swift test"},
		{"zsh -lc 'swift build'", "swift", "swift build"},
		{"timeout 600 ./gradlew test", "android", "gradlew test"},
		{"timeout -k 5 10m swift test", "swift", "swift test"},
		{"nohup ./gradlew test > build.log 2>&1 &", "android", "gradlew test"},
		{"sh gradlew test", "android", "gradlew test"},
	} {
		job, ok := Classify(c.cmd)
		if !ok || job.Kind != c.kind || job.Label != c.label {
			t.Errorf("Classify(%q) = %+v, %v; want %s %q", c.cmd, job, ok, c.kind, c.label)
		}
	}
}

func TestClassifyLightShellSyntax(t *testing.T) {
	for _, cmd := range []string{
		"echo do ./gradlew test",
		"for f in gradlew; do echo $f; done",
		"bash -c 'ls -la'",
		"timeout 5 ls",
		"bash", "bash -c", "timeout", "timeout 5", "timeout -k", "nohup", "do",
	} {
		if job, ok := Classify(cmd); ok {
			t.Errorf("Classify(%q) = heavy %+v, want light", cmd, job)
		}
	}
}

// project is a folder with the given files, all executable.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const verifySh = `#!/usr/bin/env bash
# Checks to run before committing: don't skip them.
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ -z "${JAVA_HOME:-}" && -x /usr/libexec/java_home ]]; then
    JAVA_HOME="$(/usr/libexec/java_home 2>/dev/null || true)"
    export JAVA_HOME
fi

./gradlew testDebugUnitTest assembleDebug
echo "VERIFY: PASSED"
`

func TestClassifyReadsTheScriptACommandRuns(t *testing.T) {
	dir := project(t, map[string]string{
		"scripts/verify.sh": verifySh,
		"scripts/all.sh":    "cd \"$(dirname \"$0\")/..\"\nbash scripts/verify.sh\n",
	})
	for _, cmd := range []string{
		"bash scripts/verify.sh",
		"./scripts/verify.sh",
		"time bash scripts/verify.sh > verify.txt 2>&1",
		"bash -eu scripts/verify.sh",
		"bash -o pipefail scripts/verify.sh",
		"cd scripts && bash verify.sh",
		"for l in ru en; do zsh scripts/verify.sh $l; done",
		`bash -c "bash scripts/verify.sh"`,
		dir + "/scripts/verify.sh",
		"cd /nowhere; cd " + dir + " && ./scripts/verify.sh",
		"S=" + dir + "/scripts; bash $S/verify.sh",
		"export S=" + dir + "/scripts\n${S}/verify.sh",
		"R=" + dir + "; S=$R/scripts; $S/verify.sh",
		"bash scripts/all.sh", // a script that runs the script
	} {
		job, ok := ClassifyIn(dir, cmd)
		if !ok || job.Kind != "android" || job.Label != "gradlew testDebugUnitTest assembleDebug" {
			t.Errorf("ClassifyIn(%q) = %+v, %v; want the Gradle build inside", cmd, job, ok)
		}
	}
}

func TestClassifyLightScripts(t *testing.T) {
	dir := project(t, map[string]string{
		"list.sh":           "#!/bin/sh\nls -la\n",
		"loop.sh":           "#!/bin/sh\nbash loop.sh\n",
		"queued.sh":         "#!/bin/sh\nchill run -- ./gradlew test\n",
		"tool.py":           "#!/usr/bin/env python3\n'''\nswift build\n'''\n",
		"scripts/verify.sh": verifySh,
	})
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.sh"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{
		"bash list.sh",
		"./list.sh",
		"bash loop.sh",   // runs itself forever
		"bash queued.sh", // takes its turn itself: two turns would wait for each other
		"bash pipe.sh",   // reading a pipe would hang
		"bash missing.sh",
		"bash scripts",
		"python3 tool.py", "./tool.py",
		"bash -n scripts/verify.sh", // only checks the syntax
		"cat scripts/verify.sh",
		"chmod +x ./scripts/verify.sh",
		"cd $NOWHERE_KNOWN && bash scripts/verify.sh",
	} {
		if job, ok := ClassifyIn(dir, cmd); ok {
			t.Errorf("ClassifyIn(%q) = heavy %+v, want light", cmd, job)
		}
	}
	if job, ok := Classify("bash scripts/verify.sh"); ok {
		t.Errorf("without a folder, a relative script can't be found: %+v", job)
	}
}

// A script often gets its simulator as an argument.
func TestClassifyFindsTheDeviceAScriptUses(t *testing.T) {
	dir := project(t, map[string]string{
		"shots.sh": "lang=$1\ndevice=${2:-DEFAULT}\nxcodebuild test -scheme App -destination \"id=$device\"\n",
		"env.sh":   "xcodebuild test -scheme App -destination \"id=$DEVICE_FOR_TEST\"\n",
	})
	for _, c := range []struct {
		cmd  string
		want []string
	}{
		{"zsh shots.sh ru ABC-1", []string{"ios:id=ABC-1"}},
		{"zsh shots.sh ru", []string{"ios:id=DEFAULT"}},
		{"DEVICE_FOR_TEST=ABC-2 zsh env.sh", []string{"ios:id=ABC-2"}},
		{"zsh env.sh", nil}, // unknown: not a device named "$DEVICE_FOR_TEST"
	} {
		job, ok := ClassifyIn(dir, c.cmd)
		if !ok || !reflect.DeepEqual(job.Devices, c.want) {
			t.Errorf("ClassifyIn(%q) = %+v, %v; want devices %v", c.cmd, job, ok, c.want)
		}
	}
}

// Labels are kept in ~/.chill, so they show variables by name: a value may be
// a secret.
func TestClassifyLabelKeepsVariablesByName(t *testing.T) {
	t.Setenv("STORE_KEY", "s3cret")
	job, ok := Classify("OTHER=hidden; fastlane beta key:$STORE_KEY other:$OTHER")
	if !ok || strings.Contains(job.Label, "s3cret") || strings.Contains(job.Label, "hidden") {
		t.Errorf("job = %+v, %v", job, ok)
	}
}

// Agents often pass a program as a here-document: Python code isn't shell.
func TestClassifySkipsProgramsInHereDocuments(t *testing.T) {
	for _, c := range []struct {
		cmd   string
		label string // "" for light
	}{
		{"python3 - <<'EOF'\nfor l in log:\n    if 'gradle' in l: print(l)\nEOF", ""},
		{"cd app && uv run python - <<EOF | tail -3\nif 'fastlane' not in line: pass\nEOF\nls", ""},
		{"ruby <<-E\n\tif xcodebuild then puts 1 end\n\tE\nls", ""},
		{"python3 - <<'EOF'\nprint(\"don't\")\nEOF\nswift build", "swift build"},
		{"python3 - <<'EOF' && swift build\nprint(1)\nEOF", "swift build"},
		{"python3 - <<'EOF'\nno end\nswift build", "swift build"},
		// Here the text is shell, now or a moment later.
		{"bash <<'EOF'\nswift build\nEOF", "swift build"},
		{"cat > b.sh <<'EOF'\nswift build\nEOF\nbash b.sh", "swift build"},
	} {
		if job, ok := Classify(c.cmd); ok != (c.label != "") || job.Label != c.label {
			t.Errorf("Classify(%q) = %+v, %v; want %q", c.cmd, job, ok, c.label)
		}
	}
}

// Scripts often run their steps through a function of their own.
func TestClassifyFollowsAScriptsOwnFunctions(t *testing.T) {
	dir := project(t, map[string]string{
		"steps.sh": "step() {\n    local title=\"$1\"\n    shift\n    \"$@\"\n}\nstep \"Lint\" lint .\nstep \"The build\" xcodebuild -scheme App build\n",
		"outer.sh": "function step { shift; \"$@\"; }\nstep \"All steps\" bash steps.sh\n",
		"log.sh":   "say() { echo \"$@\"; }\nsay \"xcodebuild failed\"\nsay done\n",
	})
	for cmd, want := range map[string]string{
		"bash steps.sh": "xcodebuild -scheme App build",
		"bash outer.sh": "xcodebuild -scheme App build",
		"quiet() { \"$@\" > log; }; quiet swift test": "swift test",
		"bash log.sh":     "",
		"step swift test": "", // no such function here
	} {
		if job, ok := ClassifyIn(dir, cmd); ok != (want != "") || job.Label != want {
			t.Errorf("ClassifyIn(%q) = %+v, %v; want %q", cmd, job, ok, want)
		}
	}
}

func TestClassifyNamesTheScriptWithTheBuild(t *testing.T) {
	dir := project(t, map[string]string{
		"scripts/verify.sh": verifySh,
		"scripts/all.sh":    "bash scripts/verify.sh\n",
	})
	for cmd, want := range map[string]string{
		"bash scripts/verify.sh":                    "verify.sh",
		"S=scripts; for i in 1; do $S/all.sh; done": "all.sh", // the one the command runs
		"./gradlew test":                            "",
	} {
		if job, _ := ClassifyIn(dir, cmd); job.Script != want {
			t.Errorf("ClassifyIn(%q).Script = %q, want %q", cmd, job.Script, want)
		}
	}
}

func TestShellsRunningFindsTheWholeCommand(t *testing.T) {
	tree := NewTree([]Proc{
		{PID: 10, PPID: 1, Args: "claude"},
		{PID: 11, PPID: 10, Args: "/bin/zsh -c eval 'time bash $S/verify.sh | tail'"},
		{PID: 12, PPID: 11, Args: "bash /p/scripts/verify.sh"},
		{PID: 13, PPID: 10, Args: "tail -f verify.sh.log"},
		{PID: 20, PPID: 1, Args: "codex"},
		{PID: 21, PPID: 20, Args: "bash scripts/verify.sh"},
	})
	if got := tree.ShellsRunning("verify.sh", 10); !reflect.DeepEqual(got, []int{11}) {
		t.Errorf("under 10: %v, want only the outer shell 11", got)
	}
	if got := tree.ShellsRunning("verify.sh", 20); !reflect.DeepEqual(got, []int{21}) {
		t.Errorf("under 20: %v, want 21", got)
	}
}
