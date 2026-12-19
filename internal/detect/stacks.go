package detect

import "strings"

// otherKind recognizes heavy builds and test runs outside mobile: Rust, Go,
// Docker, web bundlers, JS and Python tests, Maven, .NET, Bazel and CMake.
// Commands that keep running (watch modes, dev servers, cargo run, compose up)
// are never heavy: they would hold a turn forever.
func otherKind(head string, args []string) string {
	if longRunning(args) {
		return ""
	}
	sub := firstPlain(args)
	switch head {
	case "cargo":
		if strings.HasPrefix(sub, "+") { // cargo +nightly build
			sub = firstPlain(skipToolchain(args))
		}
		if in(sub, "build", "b", "test", "t", "check", "c", "clippy", "bench", "nextest") {
			return "rust"
		}
	case "go":
		if in(sub, "build", "test", "install") {
			return "go"
		}
	case "docker":
		switch sub {
		case "build":
			return "docker"
		case "buildx":
			if in(firstPlain(after(args, "buildx")), "build", "bake", "b") {
				return "docker"
			}
		case "compose":
			if composeBuild(after(args, "compose")) {
				return "docker"
			}
		}
	case "docker-compose":
		if composeBuild(args) {
			return "docker"
		}
	case "next", "vite", "astro", "ng":
		if sub == "build" && !hasAny(args, []string{"-w"}) {
			return "web"
		}
	case "nuxt", "nuxi":
		if in(sub, "build", "generate") {
			return "web"
		}
	case "webpack", "webpack-cli":
		if !in(sub, "serve", "watch", "help", "info", "configtest", "init", "version") && !hasAny(args, append([]string{"-w"}, quickFlags...)) {
			return "web"
		}
	case "turbo":
		if sub == "run" {
			sub = firstPlain(after(args, "run"))
		}
		if heavyTask(sub) {
			return "web"
		}
	case "nx":
		if in(sub, "run-many", "affected") && heavyTargets(args) || heavyTask(sub) {
			return "web"
		}
		if sub == "run" {
			target := firstPlain(after(args, "run"))
			if i := strings.LastIndexByte(target, ':'); i >= 0 && heavyTask(target[i+1:]) {
				return "web"
			}
		}
	case "jest":
		if !hasAny(args, append([]string{"--listTests", "--showConfig"}, quickFlags...)) {
			return "js-test"
		}
	case "vitest":
		if !in(sub, "watch", "dev", "init", "list") && !hasAny(args, append([]string{"-w"}, quickFlags...)) {
			return "js-test"
		}
	case "playwright":
		if sub == "test" && !hasAny(args, []string{"--debug", "--list"}) {
			return "js-test"
		}
	case "bun":
		if sub == "test" {
			return "js-test"
		}
	case "pytest", "py.test":
		if !hasAny(args, append([]string{"--collect-only", "--co", "--fixtures", "--markers"}, quickFlags...)) {
			return "python"
		}
	case "tox":
		if !hasAny(args, append([]string{"-l", "--listenvs", "-a", "--listenvs-all"}, quickFlags...)) {
			return "python"
		}
	case "mvn", "mvnw":
		if mavenBuild(args) {
			return "jvm"
		}
	case "dotnet":
		if in(sub, "build", "test", "publish", "pack") {
			return "dotnet"
		}
	case "bazel", "bazelisk":
		if in(sub, "build", "test", "coverage") {
			return "bazel"
		}
	case "cmake":
		if hasAny(args, []string{"--build"}) {
			return "cmake"
		}
	}
	if strings.HasPrefix(head, "python") {
		// python -m pytest, python3.12 -m tox
		for i, a := range args {
			if a == "-m" && i+1 < len(args) {
				return otherKind(args[i+1], args[i+2:])
			}
		}
	}
	return ""
}

// heavyScript reports whether a package.json script is a build or a test run:
// build, test, build:prod, test:unit, but not test:watch or anything that serves.
func heavyScript(words []string) bool {
	name := words[0]
	if longRunning(words[1:]) || strings.Contains(name, "watch") || strings.Contains(name, "serve") {
		return false
	}
	return heavyTask(name)
}

func heavyTask(name string) bool {
	return name == "build" || name == "test" || strings.HasPrefix(name, "build:") || strings.HasPrefix(name, "test:")
}

var quickFlags = []string{"--version", "-V", "--help", "-h"}

// longRunning reports watch and interactive modes anywhere in the arguments,
// after "--" too (npm test -- --watch).
func longRunning(args []string) bool {
	for _, a := range args {
		switch {
		case a == "--watch", a == "--watchAll", a == "--ui", a == "--serve":
			return true
		case strings.HasPrefix(a, "--watch=") || strings.HasPrefix(a, "--watchAll="):
			if v := a[strings.IndexByte(a, '=')+1:]; v != "false" && v != "0" {
				return true
			}
		}
	}
	return false
}

// composeBuild reports whether the compose subcommand is build (not up --build).
func composeBuild(args []string) bool {
	for _, a := range args {
		switch a {
		case "build":
			return true
		case "up", "run", "down", "start", "stop", "restart", "ps", "logs", "pull", "push", "exec", "config", "create", "watch":
			return false
		}
	}
	return false
}

func after(args []string, word string) []string {
	for i, a := range args {
		if a == word {
			return args[i+1:]
		}
	}
	return nil
}

func skipToolchain(args []string) []string {
	for i, a := range args {
		if strings.HasPrefix(a, "+") {
			return args[i+1:]
		}
	}
	return args
}

func in(s string, set ...string) bool {
	for _, x := range set {
		if s == x {
			return true
		}
	}
	return false
}

// withoutAssignments drops leading VAR=value words, for a label.
func withoutAssignments(words []string) []string {
	for len(words) > 0 {
		if _, _, ok := assignment(words[0]); !ok {
			break
		}
		words = words[1:]
	}
	return words
}

// heavyTargets reads nx's -t/--target/--targets values: heavy when one is a
// build or test and none serves or watches (nx run-many -t serve never ends).
func heavyTargets(args []string) bool {
	var targets []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, ok := strings.CutPrefix(a, "--targets="); ok {
			targets = append(targets, strings.Split(v, ",")...)
		} else if v, ok := strings.CutPrefix(a, "--target="); ok {
			targets = append(targets, strings.Split(v, ",")...)
		} else if a == "-t" || a == "--target" || a == "--targets" {
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				targets = append(targets, strings.Split(args[i], ",")...)
			}
		}
	}
	heavy := false
	for _, t := range targets {
		if strings.Contains(t, "serve") || strings.Contains(t, "dev") || strings.Contains(t, "watch") || t == "start" {
			return false
		}
		heavy = heavy || heavyTask(t)
	}
	return heavy
}

var mavenPhases = []string{"clean", "validate", "compile", "test-compile", "test", "package", "verify", "install", "deploy"}

// mavenBuild reports a Maven run with a lifecycle phase and no goal that keeps
// a server running (spring-boot:run, quarkus:dev, jetty:run, exec:java).
func mavenBuild(args []string) bool {
	// -V is "show the version and build", unlike -v.
	if hasAny(args, []string{"-v", "--version", "-h", "--help"}) {
		return false
	}
	phase := false
	for _, a := range args {
		if strings.HasPrefix(a, "exec:") || strings.HasSuffix(a, ":run") || strings.HasSuffix(a, ":dev") ||
			strings.HasSuffix(a, ":start") || strings.HasSuffix(a, ":debug") {
			return false
		}
		phase = phase || in(a, mavenPhases...)
	}
	return phase
}
