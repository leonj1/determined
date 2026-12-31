package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestReadmeGoVersionMatchesGoMod guards against the README advertising a Go
// toolchain older than the one go.mod and the Dockerfiles require, which makes
// the Go toolchain reject builds for developers following the README.
func TestReadmeGoVersionMatchesGoMod(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(data)
	}

	goMod := read("go.mod")
	goModMatch := regexp.MustCompile(`(?m)^go\s+(\d+)\.(\d+)`).FindStringSubmatch(goMod)
	if goModMatch == nil {
		t.Fatal("go.mod has no go directive")
	}
	want := goModMatch[1] + "." + goModMatch[2]

	rreadme := read("README.md")
	readmeMatch := regexp.MustCompile(`requires Go (\d+\.\d+)`).FindStringSubmatch(rreadme)
	if readmeMatch == nil {
		t.Fatal("README.md does not state the required Go version")
	}
	if readmeMatch[1] != want {
		t.Errorf("README requires Go %s, go.mod declares Go %s", readmeMatch[1], want)
	}

	for _, name := range []string{"Dockerfile.build", "Dockerfile.test"} {
		dockerfile := read(name)
		match := regexp.MustCompile(`FROM golang:(\d+\.\d+)`).FindStringSubmatch(dockerfile)
		if match == nil {
			t.Errorf("%s has no golang image", name)
			continue
		}
		if match[1] != want {
			t.Errorf("%s uses golang:%s, go.mod declares Go %s", name, match[1], want)
		}
	}
}
