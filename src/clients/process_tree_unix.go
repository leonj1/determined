//go:build !windows

package clients

import (
	"errors"
	"os/exec"
	"syscall"
)

// prepareProcessTreeCancellation puts the child in its own process group and
// kills the whole group when the invocation context is canceled. Descendants
// inherit the group, so they stop too instead of continuing to modify the
// checkout or holding inherited output pipes open.
func prepareProcessTreeCancellation(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
}
