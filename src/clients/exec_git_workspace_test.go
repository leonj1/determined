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

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeRepoFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func initSquashRepo(t *testing.T) (string, models.CommitSHA, string) {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init")
	runGit(t, dir, "symbolic-ref", "HEAD", "refs/heads/master")
	runGit(t, dir, "config", "user.email", "test@example.com")
	runGit(t, dir, "config", "user.name", "Test")
	runGit(t, dir, "config", "commit.gpgsign", "false")
	writeRepoFile(t, dir, "base.txt", "base\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "base")
	base := models.CommitSHA(runGit(t, dir, "rev-parse", "HEAD"))
	writeRepoFile(t, dir, "feature.txt", "feature\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-m", "milestone checkpoint")
	return dir, base, runGit(t, dir, "rev-parse", "HEAD")
}

func installSquashRejectingHook(t *testing.T, dir string) {
	t.Helper()
	hook := filepath.Join(dir, ".git", "hooks", "commit-msg")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("create hooks dir: %v", err)
	}
	script := "#!/bin/sh\nif grep -q 'Squashed from determined run commits' \"$1\"; then\n" +
		"  echo 'squash rejected by hook' >&2\n  exit 1\nfi\nexit 0\n"
	if err := os.WriteFile(hook, []byte(script), 0o755); err != nil {
		t.Fatalf("write commit-msg hook: %v", err)
	}
}

func TestSquashPreservesBranchTipAndIndexWhenHookRejectsCommit(t *testing.T) {
	dir, base, tip := initSquashRepo(t)
	installSquashRejectingHook(t, dir)
	t.Chdir(dir)
	treeBefore := runGit(t, dir, "write-tree")
	message := "Plan\n\nSquashed from determined run commits on determined/run-20260718-103000."

	err := clients.NewExecGitWorkspace().Squash(context.Background(), base, message)

	if err == nil || !strings.Contains(err.Error(), "squash rejected by hook") {
		t.Fatalf("Squash error = %v, want hook rejection", err)
	}
	if got := runGit(t, dir, "rev-parse", "HEAD"); got != tip {
		t.Fatalf("HEAD after rejected squash = %s, want preserved tip %s", got, tip)
	}
	if got := runGit(t, dir, "write-tree"); got != treeBefore {
		t.Fatalf("index tree after rejected squash = %s, want preserved %s", got, treeBefore)
	}
	if status := runGit(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree/index changed after rejected squash: %q", status)
	}
}
