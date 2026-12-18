package system

import (
	"encoding/binary"
	"reflect"
	"testing"
)

func procArgs2(argv, env []string) []byte {
	buf := make([]byte, 4)
	binary.LittleEndian.PutUint32(buf, uint32(len(argv)))
	buf = append(buf, "/usr/bin/xcodebuild\x00\x00\x00\x00"...)
	for _, a := range argv {
		buf = append(buf, a...)
		buf = append(buf, 0)
	}
	for _, e := range env {
		buf = append(buf, e...)
		buf = append(buf, 0)
	}
	return append(buf, 0, 0)
}

func TestParseProcArgs2(t *testing.T) {
	raw := procArgs2(
		[]string{"xcodebuild", "-destination", "platform=iOS Simulator,name=iPhone 17", "test"},
		[]string{"HOME=/Users/a", "ANDROID_SERIAL=emulator-5554"},
	)
	argv, env := parseProcArgs2(raw)
	if !reflect.DeepEqual(argv, []string{"xcodebuild", "-destination", "platform=iOS Simulator,name=iPhone 17", "test"}) {
		t.Errorf("argv = %q", argv)
	}
	if env["ANDROID_SERIAL"] != "emulator-5554" || env["HOME"] != "/Users/a" {
		t.Errorf("env = %v", env)
	}
}

func TestParseNulList(t *testing.T) {
	got := parseNulList([]byte("a\x00b c\x00\x00"))
	if !reflect.DeepEqual(got, []string{"a", "b c"}) {
		t.Errorf("got %q", got)
	}
}

func TestParseMeminfo(t *testing.T) {
	total, freePct := parseMeminfo("MemTotal:       16000000 kB\nMemFree:  100 kB\nMemAvailable:    4000000 kB\n")
	if total != 16000000*1024 || freePct != 25 {
		t.Errorf("total=%d free=%d", total, freePct)
	}
}

func TestParsePSStatSetsZombiesApart(t *testing.T) {
	procs, zombies := parsePSStat("  10     1 Ss   /bin/zsh -l\n  11    10 Z    (sleep)\n  12    10 R+   /usr/bin/xcodebuild -scheme App build\n")
	if len(procs) != 2 || procs[1].PID != 12 || procs[1].Args != "/usr/bin/xcodebuild -scheme App build" {
		t.Errorf("procs = %+v", procs)
	}
	if !zombies[11] || len(zombies) != 1 {
		t.Errorf("zombies = %v", zombies)
	}
}
