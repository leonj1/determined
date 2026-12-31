package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type makefileTarget struct {
	prerequisites []string
	recipe        []string
}

func TestMakefileDefinesLifecycleTargets(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	targets, phony := parseMakefileTargets(string(content))

	for _, name := range []string{"start", "stop", "restart"} {
		target, ok := targets[name]
		if !ok {
			t.Fatalf("Makefile is missing required %q target", name)
		}
		if len(target.prerequisites) == 0 && len(target.recipe) == 0 {
			t.Fatalf("Makefile target %q has no prerequisites or recipe", name)
		}
		if !phony[name] {
			t.Fatalf("Makefile target %q must be listed in .PHONY", name)
		}
	}

	assertStartRunsExecuteLoop(t, targets["start"])
	assertStopInterruptsRunningSession(t, targets["stop"])
	assertRestartStopsThenStarts(t, targets["restart"])
}

func assertStartRunsExecuteLoop(t *testing.T, target makefileTarget) {
	t.Helper()
	recipe := strings.Join(target.recipe, "\n")
	if !strings.Contains(recipe, "$(BIN_DIR)/$(BINARY)") {
		t.Fatalf("start recipe = %q, want it to run the built binary at $(BIN_DIR)/$(BINARY)", recipe)
	}
	if !strings.Contains(recipe, "-exec") {
		t.Fatalf("start recipe = %q, want it to run the execute loop with -exec", recipe)
	}
}

func assertStopInterruptsRunningSession(t *testing.T, target makefileTarget) {
	t.Helper()
	recipe := strings.Join(target.recipe, "\n")
	if !strings.Contains(recipe, "session.json") {
		t.Fatalf("stop recipe = %q, want it to locate the running session record", recipe)
	}
	if !strings.Contains(recipe, "kill -INT") {
		t.Fatalf("stop recipe = %q, want it to interrupt the running session with SIGINT", recipe)
	}
}

func assertRestartStopsThenStarts(t *testing.T, target makefileTarget) {
	t.Helper()
	want := []string{"stop", "start"}
	if strings.Join(target.prerequisites, " ") != strings.Join(want, " ") {
		t.Fatalf("restart prerequisites = %v, want %v", target.prerequisites, want)
	}
}

func parseMakefileTargets(content string) (map[string]makefileTarget, map[string]bool) {
	targets := map[string]makefileTarget{}
	phony := map[string]bool{}
	current := ""
	for _, raw := range strings.Split(content, "\n") {
		if strings.HasPrefix(raw, "\t") {
			if current != "" {
				target := targets[current]
				target.recipe = append(target.recipe, strings.TrimSpace(raw))
				targets[current] = target
			}
			continue
		}
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			current = ""
			continue
		}
		if strings.HasPrefix(line, ".PHONY:") {
			for _, name := range strings.Fields(strings.TrimPrefix(line, ".PHONY:")) {
				phony[name] = true
			}
			current = ""
			continue
		}
		name, rest, ok := strings.Cut(line, ":")
		if !ok || strings.ContainsAny(name, "=$") || strings.HasPrefix(strings.TrimSpace(rest), "=") {
			current = ""
			continue
		}
		current = strings.TrimSpace(name)
		target := targets[current]
		target.prerequisites = append(target.prerequisites, strings.Fields(rest)...)
		targets[current] = target
	}
	return targets, phony
}
