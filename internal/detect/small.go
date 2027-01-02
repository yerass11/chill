package detect

import (
	"path/filepath"
	"strings"
)

// mostNamed is how many test files may be named for a run to count as small.
const mostNamed = 3

// namedTests reports a test run of a few files named one by one, such as
// "pytest tests/test_cart.py": it ends in seconds and takes little memory.
func namedTests(kind string, words []string) bool {
	if kind != "python" && kind != "js-test" {
		return false
	}
	args := words[1:]
	tool := filepath.Base(words[0])
	if strings.HasPrefix(tool, "python") {
		tool, args = "pytest", after(args, "pytest")
	}
	if !in(tool, "pytest", "py.test", "jest", "vitest", "bun") {
		return false
	}
	if in(firstPlain(args), "run", "test") && tool != "pytest" {
		args = after(args, firstPlain(args))
	}
	files := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if in(a, "-k", "-m", "-p", "-n", "-c", "-o", "-W", "-t", "--testNamePattern", "--config", "--timeout", "--maxfail", "--tb") {
			i++ // the flag's value
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		file, _, _ := strings.Cut(a, "::")
		if !in(filepath.Ext(file), ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts") || strings.Contains(file, "*") {
			return false
		}
		files++
	}
	return files > 0 && files <= mostNamed
}
