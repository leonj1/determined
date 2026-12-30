package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGitIn(t *testing.T, dir string, args ...string) string {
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

func TestExecutionCommitIncludesGeneratedDocsAndPreservesLocalEdits(t *testing.T) {
	home, bin, logs, repo := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	pi := filepath.Join(bin, "pi")
	script := `#!/bin/sh
prompt="$2"
case "$prompt" in
  *"Work on exactly this step"*)
    printf 'invoice created\n' > invoice.txt
    cat > STEPS.md <<'EOF'
- [x] 1. Write invoice.
  Purpose: Produce an invoice.
  Done when: invoice exists.
EOF
    ;;
  *"Audit whether the implementation"*)
    printf 'local edit\n' > local.txt
    printf 'VERDICT: SATISFIED\n'
    ;;
  *"Update the project's existing documentation"*)
    printf '# App\n\nUpdated instructions.\n' > README.md
    ;;
esac
exit 0
`
	writeTestFile(t, pi, script)
	if err := os.Chmod(pi, 0o755); err != nil {
		t.Fatalf("make pi executable: %v", err)
	}

	writeTestFile(t, filepath.Join(repo, "PLAN.md"), "# Deliver the invoice\n")
	writeTestFile(t, filepath.Join(repo, "STEPS.md"),
		"- [ ] 1. Write invoice.\n  Purpose: Produce an invoice.\n  Done when: invoice exists.\n")
	writeTestFile(t, filepath.Join(repo, "README.md"), "# App\n\nOld instructions.\n")
	writeTestFile(t, filepath.Join(repo, "local.txt"), "original local\n")
	runGitIn(t, repo, "init")
	runGitIn(t, repo, "config", "user.name", "Determined Test")
	runGitIn(t, repo, "config", "user.email", "determined@example.com")
	writeTestFile(t, filepath.Join(repo, ".git", "info", "exclude"),
		"STOP.md\nEXPLANATION.md\nQUIZ.json\n")
	runGitIn(t, repo, "add", "-A")
	runGitIn(t, repo, "commit", "-m", "initial")

	previous, err := os.Getwd()
	if err != nil {
		t.Fatalf("get working directory: %v", err)
	}
	if err := os.Chdir(repo); err != nil {
		t.Fatalf("enter test repository: %v", err)
	}
	t.Cleanup(func() { os.Chdir(previous) })

	code, output := runCLI(t, "-exec", "--tool", "pi", "--verify=false",
		"--specialized-reviews=false", "--git-checkpoint=true", "--log-dir", logs)
	if code != 0 {
		t.Fatalf("determined exited %d: %s", code, output)
	}

	if commits := runGitIn(t, repo, "rev-list", "--count", "HEAD"); commits != "2" {
		t.Fatalf("commit count = %s, want initial plus squashed run commit", commits)
	}
	readme := runGitIn(t, repo, "show", "HEAD:README.md")
	if !strings.Contains(readme, "Updated instructions.") {
		t.Fatalf("final commit omitted generated documentation: %q", readme)
	}
	if invoice := runGitIn(t, repo, "show", "HEAD:invoice.txt"); !strings.Contains(invoice, "invoice created") {
		t.Fatalf("final commit omitted implemented work: %q", invoice)
	}
	if local := runGitIn(t, repo, "show", "HEAD:local.txt"); local != "original local" {
		t.Fatalf("final commit included unrelated local edit: %q", local)
	}
	status := runGitIn(t, repo, "status", "--porcelain")
	if strings.Contains(status, "README.md") {
		t.Fatalf("generated documentation remains modified in the working tree: %q", status)
	}
	if !strings.Contains(status, " M local.txt") {
		t.Fatalf("unrelated local edit was not preserved in the working tree: %q", status)
	}
	worktreeLocal, err := os.ReadFile(filepath.Join(repo, "local.txt"))
	if err != nil || string(worktreeLocal) != "local edit\n" {
		t.Fatalf("working-tree local edit = %q (err %v), want preserved", worktreeLocal, err)
	}
}
