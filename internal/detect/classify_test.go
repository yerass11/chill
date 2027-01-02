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
		{"perl -e 'alarm 590; exec @ARGV' ./gradlew assembleDebug", "android", nil},
		{"swift build -c release", "swift", nil},
		{"swift test", "swift", nil},
		{"flutter build apk", "flutter", nil},
		{"fastlane ios beta", "fastlane", nil},
		{"npx react-native run-android", "react-native", nil},
		{"npx expo run:ios", "expo", nil},
		{"FOO=1 time nice -n 10 ./gradlew test", "android", nil},
		{"cargo build --release", "rust", nil},
		{"cargo test", "rust", nil},
		{"cargo nextest run", "rust", nil},
		{"go test ./...", "go", nil},
		{"docker build -t app .", "docker", nil},
		{"docker buildx build .", "docker", nil},
		{"docker compose build", "docker", nil},
		{"docker-compose build", "docker", nil},
		{"npx next build", "web", nil},
		{"vite build", "web", nil},
		{"npx turbo build", "web", nil},
		{"npx nx run-many -t test", "web", nil},
		{"npm run build", "script", nil},
		{"pnpm build", "script", nil},
		{"yarn test", "script", nil},
		{"npm test", "script", nil},
		{"bun run test:unit", "script", nil},
		{"bun test", "js-test", nil},
		{"npx jest src/a.test.ts", "js-test", nil},
		{"npx vitest run", "js-test", nil},
		{"npx vitest", "js-test", nil},
		{"npx playwright test", "js-test", nil},
		{"pytest -x", "python", nil},
		{"python3 -m pytest tests", "python", nil},
		{"uv run pytest", "python", nil},
		{"tox -e py312", "python", nil},
		{"./mvnw -q test", "jvm", nil},
		{"mvn package", "jvm", nil},
		{"mvn -V -B package", "jvm", nil},
		{"mvn clean install", "jvm", nil},
		{"npx nx affected -t lint test build", "web", nil},
		{"npx nx run-many --targets=build,test", "web", nil},
		{"dotnet test", "dotnet", nil},
		{"bazel build //...", "bazel", nil},
		{"cmake --build build -j8", "cmake", nil},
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
		"cargo run",
		"cargo fmt",
		"cargo --version",
		"go run .",
		"go vet ./...",
		"go version",
		"docker compose up --build",
		"docker ps",
		"docker run app",
		"npm run dev",
		"npm start",
		"npm install",
		"npm test -- --watch",
		"npx jest --watch",
		"npx jest --listTests",
		"npx vitest watch",
		"npx vitest --ui",
		"vite",
		"npx next dev",
		"npx webpack serve",
		"npx playwright show-report",
		"pytest --collect-only",
		"make test",
		"npx tsc --noEmit",
		"ng test",
		"mvn --version",
		"dotnet --info",
		"bazel version",
		"cmake -S . -B build",
		"./mvnw spring-boot:run",
		"mvn quarkus:dev",
		"mvn jetty:run",
		"mvn exec:java",
		"mvn clean spring-boot:run",
		"npx nx run-many -t serve",
		"npx nx run-many --target=serve",
		"npx nx affected -t dev",
		"npx webpack -w",
		"vite build -w",
		"npx vitest -w",
		"bun --watch test",
		"bun run --watch build",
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
