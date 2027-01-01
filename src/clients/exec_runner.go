package clients

import (
	"context"
	"io"
	"os/exec"
	"time"

	"determined/src/models"
)

// invocationPipeWaitDelay bounds how long Wait keeps waiting for inherited
// stdout/stderr pipes after the invocation exits or is canceled. Descendants
// outside the killed process group cannot stall the orchestration loop forever.
const invocationPipeWaitDelay = time.Second

// ExecCommandRunner runs invocations as real child processes.
type ExecCommandRunner struct{}

// NewExecCommandRunner constructs an ExecCommandRunner.
func NewExecCommandRunner() ExecCommandRunner { return ExecCommandRunner{} }

// Run streams the child's stdout and stderr to out and blocks until it exits.
// A cancelled context kills the child's process tree, surfaces as a non-nil
// error, and waits only a bounded time for inherited output pipes to close.
func (ExecCommandRunner) Run(ctx context.Context, inv models.Invocation, out io.Writer) error {
	cmd := exec.CommandContext(ctx, inv.Binary, inv.Args...)
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.WaitDelay = invocationPipeWaitDelay
	prepareProcessTreeCancellation(cmd)
	return cmd.Run()
}
