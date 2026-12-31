package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Issue #95: CI must run the test suite, and the release must not happen from
// a tree that fails its own tests. The release workflow only invokes
// `make build`, so `make build` must depend on the `test` target.
func TestBuildTargetGatesOnTheTestSuite(t *testing.T) {
	rules := parseMakefileRules(readRepoFile(t, "Makefile"))

	build, ok := rules["build"]
	if !ok {
		t.Fatal("Makefile has no build target")
	}
	if !hasPrerequisite(build, "test") {
		t.Fatalf(
			"build target prerequisites = %v, want the test target so CI cannot build or publish from a failing tree",
			build.prerequisites)
	}

	test, ok := rules["test"]
	if !ok {
		t.Fatal("Makefile has no test target")
	}
	if !strings.Contains(test.recipe, "docker build -f Dockerfile.test") {
		t.Fatalf("test target recipe = %q, want it to run the Dockerfile.test suite", test.recipe)
	}

	suite := readRepoFile(t, "Dockerfile.test")
	if !strings.Contains(suite, "go test") || !strings.Contains(suite, "node tests/plan_status_page_test.js") {
		t.Fatalf("Dockerfile.test must run the Go and Node.js test suites, got:\n%s", suite)
	}

	workflow := readRepoFile(t, filepath.Join(".github", "workflows", "build.yml"))
	if !strings.Contains(workflow, "make build") {
		t.Fatal("build workflow no longer invokes make build; the test gate for releases must be re-checked")
	}
}

func readRepoFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", path))
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

type makeRule struct {
	prerequisites []string
	recipe        string
}

func hasPrerequisite(rule makeRule, name string) bool {
	for _, prerequisite := range rule.prerequisites {
		if prerequisite == name {
			return true
		}
	}
	return false
}

func parseMakefileRules(source string) map[string]makeRule {
	rules := map[string]makeRule{}
	current := ""
	for _, raw := range strings.Split(source, "\n") {
		line := strings.TrimSuffix(raw, "\r")
		if strings.HasPrefix(line, "\t") {
			if current == "" {
				continue
			}
			rule := rules[current]
			rule.recipe += line + "\n"
			rules[current] = rule
			continue
		}
		if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name, rest, ok := parseMakeTargetLine(line)
		if !ok {
			current = ""
			continue
		}
		current = name
		rule, exists := rules[name]
		if !exists {
			rule.prerequisites = strings.Fields(rest)
		}
		rules[name] = rule
	}
	return rules
}

// parseMakeTargetLine recognizes a column-0 "target: prerequisites" rule and
// rejects variable assignments such as `NAME := value` and `NAME ?= value`.
func parseMakeTargetLine(line string) (string, string, bool) {
	if strings.HasPrefix(line, " ") {
		return "", "", false
	}
	colon := strings.Index(line, ":")
	if colon <= 0 {
		return "", "", false
	}
	if colon+1 < len(line) && line[colon+1] == '=' {
		return "", "", false
	}
	if equals := strings.Index(line, "="); equals >= 0 && equals < colon {
		return "", "", false
	}
	name := strings.TrimSpace(line[:colon])
	if name == "" || strings.ContainsAny(name, " \t") || strings.HasPrefix(name, ".") {
		return "", "", false
	}
	rest := line[colon+1:]
	if comment := strings.Index(rest, "#"); comment >= 0 {
		rest = rest[:comment]
	}
	return name, rest, true
}
