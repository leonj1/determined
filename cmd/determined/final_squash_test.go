package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func cliRepoGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeCLIFile(t *testing.T, dir, name, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func initCLIRepo(t *testing.T) string {
	t.Helper()
	repo := t.TempDir()
	cliRepoGit(t, repo, "init")
	cliRepoGit(t, repo, "symbolic-ref", "HEAD", "refs/heads/master")
	cliRepoGit(t, repo, "config", "user.email", "test@example.com")
	cliRepoGit(t, repo, "config", "user.name", "Test")
	cliRepoGit(t, repo, "config", "commit.gpgsign", "false")
	writeCLIFile(t, repo, "PLAN.md", "# Plan\n\nAdd a greeting file.\n", 0o644)
	writeCLIFile(t, repo, "MILESTONES.md",
		"# Milestones\n\n## Milestone 1: Greeting\n\nGoal: Add a greeting file.\n"+
			"Working state: greeting.txt exists and says hello.\n"+
			"Risks retired: none.\nDepends on: none.\n", 0o644)
	cliRepoGit(t, repo, "add", "-A")
	cliRepoGit(t, repo, "commit", "-m", "seed the plan")
	return repo
}

func installCLISquashRejectingHook(t *testing.T, repo string) {
	t.Helper()
	hooks := filepath.Join(repo, ".git", "hooks")
	if err := os.MkdirAll(hooks, 0o755); err != nil {
		t.Fatalf("create hooks dir: %v", err)
	}
	script := "#!/bin/sh\nif grep -q 'Squashed from determined run commits' \"$1\"; then\n" +
		"  echo 'squash rejected by hook' >&2\n  exit 1\nfi\nexit 0\n"
	writeCLIFile(t, hooks, "commit-msg", script, 0o755)
}

func installFakeDroid(t *testing.T, binDir string) {
	t.Helper()
	script := `#!/bin/sh
prompt="$2"
case "$prompt" in
  *"Elaborate milestone"*)
    cat > STEPS.md <<'STEPS'
# Steps

- [ ] Add a greeting file
  Purpose: Greet the user.
  Done when: greeting.txt contains hello.
STEPS
    ;;
  *"Check that every step traces"*)
    printf 'VERDICT: PASS\nRATIONALE: every step traces to the milestone goal.\n'
    ;;
  *"Work on exactly this step"*)
    printf 'hello\n' > greeting.txt
    cat > STEPS.md <<'STEPS'
# Steps

- [x] Add a greeting file
  Purpose: Greet the user.
  Done when: greeting.txt contains hello.
STEPS
    ;;
  *"Verify milestone"*)
    printf 'VERDICT: PASS\nRATIONALE: the milestone working state is reached.\n'
    ;;
  *"Audit whether the implementation"*)
    printf 'VERDICT: SATISFIED\n'
    ;;
esac
exit 0
`
	writeCLIFile(t, binDir, "droid", script, 0o755)
}

func TestRejectedFinalSquashPreservesRunBranchAndExitsNonZero(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is required")
	}
	repo := initCLIRepo(t)
	installCLISquashRejectingHook(t, repo)
	binDir := t.TempDir()
	installFakeDroid(t, binDir)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	t.Chdir(repo)

	code, output := runCLI(t, "-exec", "-milestones", "-specialized-reviews=false")

	if code == 0 {
		t.Fatalf("exit code = 0, want non-zero after rejected final squash; output:\n%s", output)
	}
	if !strings.Contains(output, "squash rejected by hook") {
		t.Fatalf("output missing rejected squash error:\n%s", output)
	}
	if branch := cliRepoGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); !strings.HasPrefix(branch, "determined/run-") {
		t.Fatalf("current branch = %q, want the run branch created by isolation", branch)
	}
	if tip := cliRepoGit(t, repo, "log", "-1", "--format=%s"); !strings.Contains(tip, "determined: milestone 1 verified") {
		t.Fatalf("run branch tip = %q, want the milestone checkpoint commit", tip)
	}
	if status := cliRepoGit(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("repository has staged or unstaged changes after rejected squash: %q", status)
	}
}
