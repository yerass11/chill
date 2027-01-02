package queue

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/yerass11/chill/internal/detect"
)

// MemoryFull is the reason a build waits although fewer builds run than the
// limit allows.
const MemoryFull = "not enough free memory for one more build"

// spare is left free for the system and the apps in use.
const spare = 1 << 30

// Typical sizes of one clean build in tenths of a GB, measured on open-source
// projects: https://github.com/yerass11/build-memory. Used until chill has
// seen the build itself.
var typical = map[string]uint64{
	"xcodebuild": 32, "swift": 32, "fastlane": 63, "gradle": 63, "flutter": 63,
	"react-native": 63, "expo": 63, "docker": 40, "cargo": 10, "go": 10,
}

const typicalOther = 21

// sizeKey names a build regardless of its simulator, flags and folder: the
// tool, the scheme and what it does.
func sizeKey(label string) string {
	f := strings.Fields(label)
	if len(f) == 0 {
		return ""
	}
	tool := strings.TrimSuffix(filepath.Base(f[0]), "w")
	key := []string{tool}
	for i := 1; i < len(f); i++ {
		w := f[i]
		if tool == "xcodebuild" {
			if w == "-scheme" && i+1 < len(f) {
				key = append(key, f[i+1])
			}
			if strings.HasPrefix(w, "-") {
				if i+1 < len(f) && !xcodeActions[f[i+1]] {
					i++ // the flag's value
				}
				continue
			}
			if xcodeActions[w] {
				key = append(key, w)
			}
			continue
		}
		if !strings.HasPrefix(w, "-") && len(key) < 3 {
			key = append(key, w)
		}
	}
	return strings.Join(key, " ")
}

var xcodeActions = map[string]bool{
	"build": true, "test": true, "archive": true, "analyze": true, "clean": true,
	"build-for-testing": true, "test-without-building": true,
}

// Learn remembers how much memory builds take, by looking at the running ones.
func Learn(s *State, builds []detect.Build) {
	for _, b := range builds {
		key := sizeKey(b.Label)
		if key == "" || b.Bytes <= s.Sizes[key] {
			continue
		}
		if s.Sizes == nil || len(s.Sizes) > 500 {
			s.Sizes = map[string]uint64{}
		}
		s.Sizes[key] = b.Bytes
	}
}

// Need is how much memory a build is expected to take: the most chill has seen
// it take, but at least half the typical size, since chill may only have seen
// its first seconds.
func Need(s *State, label string) uint64 {
	key := sizeKey(label)
	tool, _, _ := strings.Cut(key, " ")
	t, ok := typical[tool]
	if !ok {
		t = typicalOther
	}
	usual := t << 30 / 10
	seen := s.Sizes[key]
	switch {
	case seen == 0:
		return usual
	case seen < usual/2:
		return usual / 2
	}
	return seen
}

// room is the memory left for new builds, after what the running ones will
// still take. It may be negative.
func room(s *State, v View) int64 {
	free := int64(v.Available) - spare
	for _, b := range Counted(s, v) {
		if more := int64(Need(s, b.Label)) - int64(b.Bytes); more > 0 {
			free -= more
		}
	}
	for _, g := range s.Granted {
		more := int64(Need(s, g.Label))
		if stuckTurn(s, g, v) {
			continue
		}
		if g.Pinned {
			for _, b := range v.Builds {
				if within(b, g, v) {
					more -= int64(b.Bytes)
				}
			}
		}
		if more > 0 {
			free -= more
		}
	}
	return free
}

// Touch notes that devices are in use now.
func Touch(s *State, devices []string, now time.Time) {
	for _, d := range devices {
		if s.Touched == nil {
			s.Touched = map[string]time.Time{}
		}
		s.Touched[d] = now
	}
	for d, at := range s.Touched {
		if now.Sub(at) > 24*time.Hour {
			delete(s.Touched, d)
		}
	}
}

// LastTouch is when an agent last used a device, by its own name or as one of
// all devices ("ios:*", "android:*").
func LastTouch(s *State, device string) (time.Time, bool) {
	platform, _, ok := strings.Cut(device, ":")
	if !ok {
		return time.Time{}, false
	}
	last, found := s.Touched[device]
	if at, ok := s.Touched[platform+":*"]; ok && (!found || at.After(last)) {
		last, found = at, true
	}
	return last, found
}
