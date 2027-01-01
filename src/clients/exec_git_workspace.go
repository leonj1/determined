package clients

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"determined/src/models"
)

// ExecGitWorkspace performs branch-level git operations by shelling out to
// git in the working directory. It implements services.GitWorkspace.
type ExecGitWorkspace struct{}

// NewExecGitWorkspace constructs an ExecGitWorkspace.
func NewExecGitWorkspace() ExecGitWorkspace { return ExecGitWorkspace{} }

// CurrentBranch returns the checked-out branch name. A detached or unborn
// HEAD yields an error.
func (ExecGitWorkspace) CurrentBranch(ctx context.Context) (models.BranchName, error) {
	out, err := gitOutput(ctx, "rev-parse", "--abbrev-ref", "HEAD")
	return models.BranchName(out), err
}

// Head returns the SHA of the current commit.
func (ExecGitWorkspace) Head(ctx context.Context) (models.CommitSHA, error) {
	out, err := gitOutput(ctx, "rev-parse", "HEAD")
	return models.CommitSHA(out), err
}

// CreateBranch creates the named branch at HEAD and switches to it.
func (ExecGitWorkspace) CreateBranch(ctx context.Context, name models.BranchName) error {
	return gitRun(ctx, "checkout", "-b", string(name))
}

// Squash collapses every commit after base into one: a soft reset moves the
// branch back to base while keeping the accumulated tree staged, and a single
// commit records it under the given message. When the commit fails, the branch
// is restored to its pre-squash tip and the index is left untouched.
func (ExecGitWorkspace) Squash(ctx context.Context, base models.CommitSHA, message string) error {
	tip, err := gitOutput(ctx, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if err := gitRun(ctx, "reset", "--soft", string(base)); err != nil {
		return err
	}
	if err := gitRun(ctx, "commit", "-m", message); err != nil {
		return restoreTip(ctx, tip, err)
	}
	return nil
}

// restoreTip moves the branch back to its pre-squash tip after a failed squash
// commit, leaving the index untouched. The restore ignores cancellation so a
// cancelled run cannot strand the branch at base.
func restoreTip(ctx context.Context, tip string, cause error) error {
	if err := gitRun(context.WithoutCancel(ctx), "reset", "--soft", tip); err != nil {
		return fmt.Errorf("%w (restore branch to %s failed: %v)", cause, tip, err)
	}
	return cause
}

// gitOutput runs a git command and returns its trimmed stdout.
func gitOutput(ctx context.Context, args ...string) (string, error) {
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return "", gitError(args, errOut.String(), err)
	}
	return strings.TrimSpace(out.String()), nil
}

// gitRun runs a git command for its effect only.
func gitRun(ctx context.Context, args ...string) error {
	var errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Stderr = &errOut
	if err := cmd.Run(); err != nil {
		return gitError(args, errOut.String(), err)
	}
	return nil
}

// gitError wraps a failed git command with the command line and whatever git
// printed on stderr, so failures surface with their cause.
func gitError(args []string, stderr string, err error) error {
	detail := strings.TrimSpace(stderr)
	if detail == "" {
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, detail)
}
