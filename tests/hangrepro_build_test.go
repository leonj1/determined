package tests

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNormalBuildExcludesHangreproDebugHarness proves the leftover page-hang
// reproduction harness is not part of the main module's default package set,
// so `go build ./...` and `go test ./...` do not compile a second debug main
// binary or pull production services into it.
func TestNormalBuildExcludesHangreproDebugHarness(t *testing.T) {
	goCommand, err := exec.LookPath("go")
	if err != nil {
		t.Fatal("go command is required to inspect the module package set")
	}
	command := exec.Command(goCommand, "list", "-f", "{{.ImportPath}}", "./...")
	command.Dir = moduleRoot(t)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("go list ./... failed: %v\n%s", err, output)
	}

	foundMain := false
	for _, pkg := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "determined/cmd/hangrepro" {
			t.Fatalf("debug harness %s is still part of the normal module build", pkg)
		}
		if pkg == "determined/cmd/determined" {
			foundMain = true
		}
	}
	if !foundMain {
		t.Fatalf("normal package list is missing determined/cmd/determined:\n%s", output)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, currentFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test source file")
	}
	return filepath.Dir(filepath.Dir(currentFile))
}
