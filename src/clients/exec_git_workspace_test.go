package clients_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"determined/src/clients"
	"determined/src/models"
)

// TestSquashExcludesPendingStagedChanges reproduces issue #136: a run commit
// adds widget.txt, then unrelated.txt is staged before the squash. The squash
// commit must contain only the run's last commit tree, while unrelated.txt
// stays staged for the user.
func TestSquashExcludesPendingStagedChanges(t *testing.T) {
	dir := testGitRepo(t)
	base := models.CommitSHA(runTestGit(t, dir, "rev-parse", "HEAD"))
	runTestGit(t, dir, "checkout", "--quiet", "-b", "determined/run-test")
	writeTestFile(t, filepath.Join(dir, "widget.txt"), "run change\n")
	runTestGit(t, dir, "add", "widget.txt")
	runTestGit(t, dir, "commit", "--quiet", "-m", "run change")

	writeTestFile(t, filepath.Join(dir, "unrelated.txt"), "pending change\n")
	runTestGit(t, dir, "add", "unrelated.txt")

	message := "Add widgets\n\nSquashed from determined run commits on determined/run-test."
	if err := clients.NewExecGitWorkspace().Squash(context.Background(), base, message); err != nil {
		t.Fatalf("Squash() error = %v", err)
	}

	assertSquashState(t, dir, base, message)
}

func testGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is required to exercise ExecGitWorkspace")
	}
	dir := t.TempDir()
	runTestGit(t, dir, "init", "--quiet")
	runTestGit(t, dir, "config", "user.name", "Determined Test")
	runTestGit(t, dir, "config", "user.email", "determined@example.com")
	runTestGit(t, dir, "config", "commit.gpgsign", "false")
	writeTestFile(t, filepath.Join(dir, "base.txt"), "base\n")
	runTestGit(t, dir, "add", "base.txt")
	runTestGit(t, dir, "commit", "--quiet", "-m", "base")
	return dir
}

func assertSquashState(t *testing.T, dir string, base models.CommitSHA, message string) {
	t.Helper()
	if parent := runTestGit(t, dir, "rev-parse", "HEAD^"); models.CommitSHA(parent) != base {
		t.Fatalf("squash commit parent = %s, want base %s", parent, base)
	}
	committed := runTestGit(t, dir, "diff-tree", "--no-commit-id", "--name-only", "-r", "HEAD")
	if committed != "widget.txt" {
		t.Fatalf("squash commit contains %q, want only widget.txt", committed)
	}
	staged := runTestGit(t, dir, "diff", "--cached", "--name-only")
	if staged != "unrelated.txt" {
		t.Fatalf("staged changes after squash = %q, want only unrelated.txt", staged)
	}
	content, err := os.ReadFile(filepath.Join(dir, "unrelated.txt"))
	if err != nil || string(content) != "pending change\n" {
		t.Fatalf("unrelated.txt = %q (err %v), want pending change preserved", content, err)
	}
	if got := runTestGit(t, dir, "log", "-1", "--format=%B"); got != message {
		t.Fatalf("squash commit message = %q, want %q", got, message)
	}
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}
